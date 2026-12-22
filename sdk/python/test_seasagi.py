"""Wire-shape tests for the Python wrapper against a stub gateway."""
import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

from seasagi import SeasAGI, SeasAGIError


class Stub(BaseHTTPRequestHandler):
    seen = {}

    def log_message(self, *args):  # silence
        pass

    def _reply(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        Stub.seen["auth"] = self.headers.get("Authorization")
        if self.path == "/v1/models":
            self._reply(200, {"data": [{"id": "gpt-5"}]})
        else:
            self._reply(404, {"error": "nope"})

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        Stub.seen["body"] = json.loads(self.rfile.read(n) or b"{}")
        if Stub.seen["body"].get("model") == "boom":
            self._reply(500, {"error": "upstream down"})
            return
        self._reply(200, {"choices": [{"message": {"role": "assistant", "content": "hi"}}]})


class TestSeasAGI(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = HTTPServer(("127.0.0.1", 0), Stub)
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.port = cls.server.server_address[1]

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()

    def client(self):
        return SeasAGI(base_url=f"http://127.0.0.1:{self.port}/v1", token="tok-1")

    def test_models_sends_token(self):
        out = self.client().models()
        self.assertEqual(out["data"][0]["id"], "gpt-5")
        self.assertEqual(Stub.seen["auth"], "Bearer tok-1")

    def test_chat_text_and_passthrough(self):
        text = self.client().chat_text("hello", temperature=0.2)
        self.assertEqual(text, "hi")
        self.assertEqual(Stub.seen["body"]["messages"][0]["content"], "hello")
        self.assertEqual(Stub.seen["body"]["temperature"], 0.2)

    def test_error_surfaces_status(self):
        with self.assertRaises(SeasAGIError) as ctx:
            self.client().chat([{"role": "user", "content": "x"}], model="boom")
        self.assertEqual(ctx.exception.status, 500)


if __name__ == "__main__":
    unittest.main()
