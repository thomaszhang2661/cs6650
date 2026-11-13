package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"sort"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Table design: one table, one item per cart, partition key cart_id (N), no
// sort key. Items are embedded as a map product_id -> quantity:
//
//		{cart_id: 1830472911, customer_id: 42, created_at: "...", updated_at: "...",
//		 items: {"17": 2, "305": 1}}
//
//	  - GET is one GetItem (no join, no second request); 50 items is a few KB,
//	    far below the 400 KB item limit.
//	  - Add-item is one UpdateItem that increments one map entry atomically,
//	    so concurrent adds to the same cart never lose an update.
//	  - cart_id is a random 31-bit integer, not a counter: random keys spread
//	    evenly over partitions, and a counter item would itself be a hot key
//	    written on every cart creation.
//	  - The customer-index GSI (customer_id, created_at) serves customer history.
type DynamoStore struct {
	client *dynamodb.Client
	table  string
	index  string
}

func NewDynamoStore(client *dynamodb.Client, table, index string) *DynamoStore {
	return &DynamoStore{client: client, table: table, index: index}
}

func (s *DynamoStore) Name() string { return "dynamodb" }

func randomCartID() int {
	var b [4]byte
	_, _ = rand.Read(b[:])
	id := int(binary.BigEndian.Uint32(b[:]) & 0x7fffffff) // int32 range, as in the API spec
	if id == 0 {
		return 1
	}
	return id
}

func num(n int) types.AttributeValue    { return &types.AttributeValueMemberN{Value: strconv.Itoa(n)} }
func str(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }

func (s *DynamoStore) CreateCart(ctx context.Context, customerID int) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for attempt := 0; attempt < 3; attempt++ {
		id := randomCartID()
		_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String(s.table),
			Item: map[string]types.AttributeValue{
				"cart_id": num(id), "customer_id": num(customerID),
				"created_at": str(now), "updated_at": str(now),
				"items": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{}},
			},
			// Never overwrite an existing cart if two random ids collide.
			ConditionExpression: aws.String("attribute_not_exists(cart_id)"),
		})
		var ccf *types.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			continue
		}
		if err != nil {
			return 0, mapDynamoErr(err)
		}
		return id, nil
	}
	return 0, errors.New("could not find a free cart id")
}

func (s *DynamoStore) GetCart(ctx context.Context, id int, consistent bool) (Cart, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            map[string]types.AttributeValue{"cart_id": num(id)},
		ConsistentRead: aws.Bool(consistent), // false (the default) is eventually consistent
	})
	if err != nil {
		return Cart{}, mapDynamoErr(err)
	}
	if out.Item == nil {
		return Cart{}, ErrNotFound
	}
	return cartFromItem(out.Item), nil
}

func cartFromItem(item map[string]types.AttributeValue) Cart {
	c := Cart{Items: []CartItem{}}
	c.ShoppingCartID = numAttr(item["cart_id"])
	c.CustomerID = numAttr(item["customer_id"])
	c.CreatedAt = timeAttr(item["created_at"])
	c.UpdatedAt = timeAttr(item["updated_at"])
	if m, ok := item["items"].(*types.AttributeValueMemberM); ok {
		for k, v := range m.Value {
			pid, _ := strconv.Atoi(k)
			c.Items = append(c.Items, CartItem{ProductID: pid, Quantity: numAttr(v)})
		}
		sort.Slice(c.Items, func(i, j int) bool { return c.Items[i].ProductID < c.Items[j].ProductID })
	}
	return c
}

func numAttr(v types.AttributeValue) int {
	if n, ok := v.(*types.AttributeValueMemberN); ok {
		i, _ := strconv.Atoi(n.Value)
		return i
	}
	return 0
}

func timeAttr(v types.AttributeValue) time.Time {
	if s, ok := v.(*types.AttributeValueMemberS); ok {
		t, _ := time.Parse(time.RFC3339Nano, s.Value)
		return t
	}
	return time.Time{}
}

// AddItem is a single conditional UpdateItem: the cart must exist, and a new
// product is accepted only while the cart has fewer than 50 lines. On a failed
// condition DynamoDB returns the old item, which tells "no such cart" from
// "cart full" without a second request.
func (s *DynamoStore) AddItem(ctx context.Context, cartID, productID, quantity int) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:        aws.String(s.table),
		Key:              map[string]types.AttributeValue{"cart_id": num(cartID)},
		UpdateExpression: aws.String("SET #items.#pid = if_not_exists(#items.#pid, :zero) + :qty, updated_at = :now"),
		ConditionExpression: aws.String(
			"attribute_exists(cart_id) AND (attribute_exists(#items.#pid) OR size(#items) < :max)"),
		ExpressionAttributeNames: map[string]string{"#items": "items", "#pid": strconv.Itoa(productID)},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":zero": num(0), ":qty": num(quantity), ":max": num(maxItemsPerCart),
			":now": str(time.Now().UTC().Format(time.RFC3339Nano)),
		},
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	})
	var ccf *types.ConditionalCheckFailedException
	if errors.As(err, &ccf) {
		if len(ccf.Item) == 0 {
			return ErrNotFound
		}
		return ErrCartFull
	}
	return mapDynamoErr(err)
}

func (s *DynamoStore) CustomerCarts(ctx context.Context, customerID, limit int) ([]CartSummary, error) {
	// GSIs are always eventually consistent: a cart created a moment ago may
	// not be listed yet.
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		IndexName:                 aws.String(s.index),
		KeyConditionExpression:    aws.String("customer_id = :c"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":c": num(customerID)},
		ScanIndexForward:          aws.Bool(false), // newest first
		Limit:                     aws.Int32(int32(limit)),
	})
	if err != nil {
		return nil, mapDynamoErr(err)
	}
	items := out.Items
	if len(items) > 0 && items[0]["updated_at"] == nil {
		// KEYS_ONLY index: it holds only cart_id, customer_id and created_at,
		// so adds (which change items and updated_at) never write to it. The
		// price is one BatchGetItem here to fetch the summaries.
		if items, err = s.batchGet(ctx, items); err != nil {
			return nil, mapDynamoErr(err)
		}
	}
	res := []CartSummary{}
	for _, item := range items {
		c := cartFromItem(item)
		res = append(res, CartSummary{ShoppingCartID: c.ShoppingCartID, ItemCount: len(c.Items),
			CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt})
	}
	return res, nil
}

// batchGet reads the full items for index entries (at most 100, the query
// limit), keeping the index order (newest first).
func (s *DynamoStore) batchGet(ctx context.Context, keys []map[string]types.AttributeValue) ([]map[string]types.AttributeValue, error) {
	req := make([]map[string]types.AttributeValue, len(keys))
	for i, k := range keys {
		req[i] = map[string]types.AttributeValue{"cart_id": k["cart_id"]}
	}
	byID := map[string]map[string]types.AttributeValue{}
	for len(req) > 0 {
		out, err := s.client.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{
			RequestItems: map[string]types.KeysAndAttributes{s.table: {Keys: req}},
		})
		if err != nil {
			return nil, err
		}
		for _, it := range out.Responses[s.table] {
			byID[it["cart_id"].(*types.AttributeValueMemberN).Value] = it
		}
		req = nil
		if u, ok := out.UnprocessedKeys[s.table]; ok { // throttled part of the batch: retry it
			req = u.Keys
		}
	}
	res := make([]map[string]types.AttributeValue, 0, len(keys))
	for _, k := range keys {
		if it, ok := byID[k["cart_id"].(*types.AttributeValueMemberN).Value]; ok {
			res = append(res, it)
		}
	}
	return res, nil
}

func (s *DynamoStore) Stats() map[string]any { return map[string]any{"table": s.table} }
func (s *DynamoStore) Close() error          { return nil }

// mapDynamoErr turns throttling into ErrBusy (503); the SDK has already
// retried with backoff before returning it.
func mapDynamoErr(err error) error {
	if err == nil {
		return nil
	}
	var pte *types.ProvisionedThroughputExceededException
	var rle *types.RequestLimitExceeded
	if errors.As(err, &pte) || errors.As(err, &rle) {
		return ErrBusy
	}
	return err
}
