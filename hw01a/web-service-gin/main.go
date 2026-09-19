package main

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// album represents data about a record album.
type album struct {
    ID     string  `json:"id"`
    Title  string  `json:"title"`
    Artist string  `json:"artist"`
    Price  float64 `json:"price"`
}

func main() {
    router := gin.Default()
    router.GET("/albums", getAlbums)
    router.GET("/albums/:id", getAlbumByID)
    router.POST("/albums", postAlbums)

    router.Run("0.0.0.0:8080")
}


// albums slice to seed record album data.
var albums = []album{
    {ID: "1", Title: "Blue Train", Artist: "John Coltrane", Price: 56.99},
    {ID: "2", Title: "Jeru", Artist: "Gerry Mulligan", Price: 17.99},
    {ID: "3", Title: "Sarah Vaughan and Clifford Brown", Artist: "Sarah Vaughan", Price: 39.99},
}

// getAlbums responds with the list of all albums as JSON.
func getAlbums(c *gin.Context) {
    c.IndentedJSON(http.StatusOK, albums)
}

/*
这一行代码,IndentedJSON 这个方法内部大致会做这几件事(按顺序):

序列化(Marshal):把 albums(一个 Go 的 struct 切片)转换成带缩进格式的 JSON 文本
写响应状态码:把第一个参数 http.StatusOK(也就是 200)写进 HTTP 响应的状态行
写响应头(Header):自动设置 Content-Type: application/json 这样的响应头,告诉客户端"这是 JSON 格式的数据"
写响应体(Body):把第 1 步生成的 JSON 文本,真正写入这次 HTTP 连接的响应体,发送给客户端

func IndentedJSON(w http.ResponseWriter, code int, obj interface{}) {
    jsonBytes, _ := json.MarshalIndent(obj, "", "    ")  // ① 序列化成带缩进的 JSON
    w.Header().Set("Content-Type", "application/json")  // ② 设置响应头
    w.WriteHeader(code)                                   // ③ 写入状态码
    w.Write(jsonBytes)                                    // ④ 把 JSON 字节写入响应体
}
*/

// postAlbums adds an album from JSON received in the request body.
func postAlbums(c *gin.Context) {
    var newAlbum album

    // Call BindJSON to bind the received JSON to
    // newAlbum.
    if err := c.BindJSON(&newAlbum); err != nil {
        return
    }

	// 	"绑定(Bind)"具体是什么意思
	// "绑定"这个词听起来有点抽象,拆开来说其实就是:
	// 把 HTTP 请求体(request body)里的 JSON 文本,读出来,解析(反序列化)成一个 Go 的结构体变量,并把值填进这个变量里。

    // Add the new album to the slice.
    albums = append(albums, newAlbum)
    c.IndentedJSON(http.StatusCreated, newAlbum)
}


// getAlbumByID locates the album whose ID value matches the id
// parameter sent by the client, then returns that album as a response.
func getAlbumByID(c *gin.Context) {
    id := c.Param("id")

    // Loop over the list of albums, looking for
    // an album whose ID value matches the parameter.
    for _, a := range albums {
        if a.ID == id {
            c.IndentedJSON(http.StatusOK, a)
            return
        }
    }
    c.IndentedJSON(http.StatusNotFound, gin.H{"message": "album not found"})
}