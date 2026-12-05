package main

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// DynamoStore keeps metadata in three DynamoDB tables:
//
//	albums   PK album_id                  title, description, owner
//	counters PK album_id                  next_seq (atomic counter, ADD)
//	photos   PK photo_id                  album_id, seq, status, url
//
// photos is keyed by photo_id, not album_id: ChaosArena's upload load puts
// thousands of photos into one album, and with album_id as the partition key
// they all hit one partition (~1,000 WCU/s cap) and were throttled. photo_id
// is a random UUID, so writes and status polls spread over every partition.
// album_id is kept as an attribute and checked, so a photo is only visible
// (and deletable) under the album it was uploaded to.
//
// Every read is strongly consistent, so a GET right after a PUT on another
// instance sees the write (the contract checks read-after-write).
type DynamoStore struct {
	db                       *dynamodb.Client
	albums, counters, photos string
	scanSegments             int32
}

func NewDynamoStore(db *dynamodb.Client, albums, counters, photos string) *DynamoStore {
	return &DynamoStore{db: db, albums: albums, counters: counters, photos: photos, scanSegments: 16}
}

func s(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func str(item map[string]types.AttributeValue, k string) string {
	if v, ok := item[k].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func num(item map[string]types.AttributeValue, k string) int64 {
	if v, ok := item[k].(*types.AttributeValueMemberN); ok {
		n, _ := strconv.ParseInt(v.Value, 10, 64)
		return n
	}
	return 0
}

func albumFrom(item map[string]types.AttributeValue) Album {
	return Album{
		AlbumID:     str(item, "album_id"),
		Title:       str(item, "title"),
		Description: str(item, "description"),
		Owner:       str(item, "owner"),
	}
}

func (d *DynamoStore) PutAlbum(ctx context.Context, a Album) (bool, error) {
	// PutItem is idempotent on the key: a second PUT replaces, never duplicates.
	// ALL_OLD tells us in the same round trip whether the album already existed.
	out, err := d.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: &d.albums,
		Item: map[string]types.AttributeValue{
			"album_id":    s(a.AlbumID),
			"title":       s(a.Title),
			"description": s(a.Description),
			"owner":       s(a.Owner),
		},
		ReturnValues: types.ReturnValueAllOld,
	})
	if err != nil {
		return false, err
	}
	return len(out.Attributes) == 0, nil
}

func (d *DynamoStore) GetAlbum(ctx context.Context, id string) (Album, bool, error) {
	out, err := d.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      &d.albums,
		Key:            map[string]types.AttributeValue{"album_id": s(id)},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil || out.Item == nil {
		return Album{}, false, err
	}
	return albumFrom(out.Item), true, nil
}

// ListAlbums runs a parallel, strongly consistent Scan and follows
// LastEvaluatedKey on every segment, because a Scan page stops at 1 MB.
func (d *DynamoStore) ListAlbums(ctx context.Context) ([]Album, error) {
	var (
		mu       sync.Mutex
		all      []Album
		firstErr error
		wg       sync.WaitGroup
	)
	for seg := int32(0); seg < d.scanSegments; seg++ {
		wg.Add(1)
		go func(seg int32) {
			defer wg.Done()
			p := dynamodb.NewScanPaginator(d.db, &dynamodb.ScanInput{
				TableName:      &d.albums,
				ConsistentRead: aws.Bool(true),
				Segment:        aws.Int32(seg),
				TotalSegments:  aws.Int32(d.scanSegments),
			})
			var local []Album
			for p.HasMorePages() {
				page, err := p.NextPage(ctx)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				for _, it := range page.Items {
					local = append(local, albumFrom(it))
				}
			}
			mu.Lock()
			all = append(all, local...)
			mu.Unlock()
		}(seg)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return all, nil
}

// NextSeq is the distributed atomic counter: DynamoDB applies ADD to one item
// serially, so concurrent uploads to the same album, from any instance, get
// distinct, gap-free values 1, 2, 3, ...
func (d *DynamoStore) NextSeq(ctx context.Context, id string) (int64, error) {
	out, err := d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 &d.counters,
		Key:                       map[string]types.AttributeValue{"album_id": s(id)},
		UpdateExpression:          aws.String("ADD next_seq :one"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": &types.AttributeValueMemberN{Value: "1"}},
		ReturnValues:              types.ReturnValueUpdatedNew,
	})
	if err != nil {
		return 0, err
	}
	return num(out.Attributes, "next_seq"), nil
}

func (d *DynamoStore) PutPhoto(ctx context.Context, p Photo) error {
	item := map[string]types.AttributeValue{
		"album_id": s(p.AlbumID),
		"photo_id": s(p.PhotoID),
		"seq":      &types.AttributeValueMemberN{Value: strconv.FormatInt(p.Seq, 10)},
		"status":   s(p.Status),
	}
	if p.URL != "" {
		item["url"] = s(p.URL)
	}
	_, err := d.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &d.photos, Item: item})
	return err
}

func (d *DynamoStore) photoKey(photoID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"photo_id": s(photoID)}
}

func (d *DynamoStore) GetPhoto(ctx context.Context, albumID, photoID string) (Photo, bool, error) {
	out, err := d.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      &d.photos,
		Key:            d.photoKey(photoID),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil || out.Item == nil || str(out.Item, "album_id") != albumID {
		return Photo{}, false, err
	}
	return Photo{
		AlbumID: albumID,
		PhotoID: photoID,
		Seq:     num(out.Item, "seq"),
		Status:  str(out.Item, "status"),
		URL:     str(out.Item, "url"),
	}, true, nil
}

func (d *DynamoStore) FinishPhoto(ctx context.Context, albumID, photoID, status, url string) (bool, error) {
	update := "SET #s = :st"
	vals := map[string]types.AttributeValue{":st": s(status), ":p": s(StatusProcessing), ":a": s(albumID)}
	if url != "" {
		update += ", #u = :u"
		vals[":u"] = s(url)
	}
	names := map[string]string{"#s": "status"}
	if url != "" {
		names["#u"] = "url"
	}
	_, err := d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 &d.photos,
		Key:                       d.photoKey(photoID),
		UpdateExpression:          aws.String(update),
		ConditionExpression:       aws.String("album_id = :a AND #s = :p"),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: vals,
	})
	var ccf *types.ConditionalCheckFailedException
	if errors.As(err, &ccf) {
		return false, nil
	}
	return err == nil, err
}

func (d *DynamoStore) DeletePhoto(ctx context.Context, albumID, photoID string) (bool, error) {
	// The condition makes a missing photo, or one from another album, fail
	// with ConditionalCheckFailed instead of silently deleting nothing.
	_, err := d.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName:                 &d.photos,
		Key:                       d.photoKey(photoID),
		ConditionExpression:       aws.String("album_id = :a"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":a": s(albumID)},
	})
	var ccf *types.ConditionalCheckFailedException
	if errors.As(err, &ccf) {
		return false, nil
	}
	return err == nil, err
}
