package albums

/*
* Definer and storage of albums for the KV_PROTOCOL.
* 并发版本：所有对共享存储的访问都受一把读写锁保护。
 */

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ///////////////////////// ALBUM 类型（未改动） /////////////////////////

type Album struct {
	id     string
	title  string
	artist string
	price  float64
}

func (this Album) Title() string   { return this.title }
func (this Album) Artist() string  { return this.artist }
func (this Album) Price() float64  { return this.price }

// ///////////////////////// 共享存储 /////////////////////////

// albumKey 用作去重索引的键：标题、作者、价格完全相同才算同一张专辑。
// struct 的字段都是可比较类型，所以可以直接当 map 的 key。
type albumKey struct {
	title  string
	artist string
	price  float64
}

var (
	// mu 保护下面三个变量。任何读写它们的代码都必须先拿锁。
	mu sync.RWMutex

	// albums 按插入顺序保存所有专辑，DUMP 时按这个顺序输出。
	albums = []Album{
		{id: "0", title: "Blue Train", artist: "John Coltrane", price: 56.99},
		{id: "1", title: "Jeru", artist: "Gerry Mulligan", price: 17.99},
		{id: "2", title: "Sarah Vaughan and Clifford Brown", artist: "Sarah Vaughan", price: 39.99},
	}

	// byID：ID -> 在 albums 中的下标，让 GET 从线性扫描变成常数时间。
	byID = map[string]int{}

	// byKey：专辑内容 -> ID，让 STORE 判断"是否已存在"变成常数时间。
	byKey = map[albumKey]uint{}
)

// init 在包被加载时自动执行一次，用预置数据建好两个索引。
func init() {
	for idx, a := range albums {
		byID[a.id] = idx
		byKey[albumKey{a.title, a.artist, a.price}] = uint(idx)
	}
}

// ///////////////////////// 写操作：写锁 /////////////////////////

/*
 * 存储专辑，返回它的 ID。
 * "检查是否存在、生成新 ID、插入"三步必须在同一把写锁里完成，
 * 否则两个客户端可能同时发现"不存在"，得到重复的专辑或相同的 ID。
 */
func Store_album(title, artist string, price float64) uint {
	mu.Lock()
	defer mu.Unlock()

	key := albumKey{title, artist, price}
	if id, ok := byKey[key]; ok {
		return id // 已存在，直接返回原 ID
	}

	id := uint(len(albums))
	idStr := fmt.Sprintf("%v", id)
	albums = append(albums, Album{idStr, title, artist, price})

	byKey[key] = id
	byID[idStr] = len(albums) - 1
	return id
}

// ///////////////////////// 读操作：读锁 /////////////////////////

/*
 * 返回全部专辑的拷贝（快照）。
 * 只在拷贝期间持有读锁；调用者拿到拷贝后慢慢发给客户端，不再占锁。
 */
func Retrieve_all() []Album {
	mu.RLock()
	defer mu.RUnlock()

	result := make([]Album, len(albums))
	copy(result, albums)
	return result
}

// 返回标题包含 phrase 的专辑（新建的 slice，也是快照）。
func Search_titles_with_phrase(phrase string) []Album {
	mu.RLock()
	defer mu.RUnlock()

	result := make([]Album, 0)
	for _, album := range albums {
		if strings.Contains(album.title, phrase) {
			result = append(result, album)
		}
	}
	return result
}

/*
 * 按 ID 查找专辑。
 * 返回的是专辑的拷贝的指针，而不是指向共享 slice 内部的指针：
 * 否则锁释放后，调用者通过这个指针读数据时，可能正赶上别的 goroutine
 * 在 append（slice 扩容会搬迁底层数组），又变成了数据竞争。
 */
func Retrieve_by_id(id string) (*Album, error) {
	mu.RLock()
	defer mu.RUnlock()

	idx, ok := byID[id]
	if !ok {
		return nil, errors.New("ID not found")
	}
	album := albums[idx] // 在锁内复制一份
	return &album, nil
}