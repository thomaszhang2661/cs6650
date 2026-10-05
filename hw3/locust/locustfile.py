import random
from locust import FastHttpUser, task, between
# from locust import HttpUser, task, between

# class AlbumUser(HttpUser):

class AlbumUser(FastHttpUser):
    # 每个用户两次请求之间等待 0.1 到 0.5 秒，防止把电脑 CPU 打满
    wait_time = between(0.1, 0.5)

    @task(3)   # 权重 3：GET 和 POST 的比例为 3:1
    def get_albums(self):
        self.client.get("/albums")

    @task(1)   # 权重 1
    def post_album(self):
        self.client.post("/albums", json={
            "id": str(random.randint(1, 1_000_000)),
            "title": "Load Test",
            "artist": "Locust",
            "price": 9.99,
        })