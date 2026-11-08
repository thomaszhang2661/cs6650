jian-cs6650-mapreduce-11039


                    协调器(我的笔记本)
                 cmd/client  →  job.Run
                 只传 S3 key(几百字节)
        ┌───────────┬──────────────┬──────────────┐
        ▼           ▼              ▼              ▼
    Splitter   Mapper ×3 (并行)   Reducer
        │           │              │
        └───────────┴──────┬───────┘
                           ▼
                      S3 桶(共享存储)
   input/hamlet.txt
   jobs/<job>/chunks/chunk-{0,1,2}.txt      ← splitter 写
   jobs/<job>/map-output/chunk-{0,1,2}.json ← mapper 写
   jobs/<job>/final/result.json             ← reducer 写
