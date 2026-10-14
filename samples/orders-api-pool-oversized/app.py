"""The orders service with a connection pool in front of AWS. POOL_MAX is the only thing that differs
between the two pool samples (see README.md).

POST /orders {"item": "...", "qty": 2} stores the order in the table and queues a message, both
through the pool. GET /health answers 200. Standard library only.
"""
import http.client
import json
import os
import threading
import urllib.parse
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ENDPOINT = urllib.parse.urlparse(os.environ.get("AWS_ENDPOINT_URL", "http://localhost:4566"))
REGION = os.environ.get("AWS_REGION", "us-east-1")
POOL_MAX = 500  # most connections to AWS this service will open at once
TIMEOUT = 10  # seconds, for every call to AWS


def find(prefix, suffix):
    for key, value in os.environ.items():
        if key.startswith(prefix) and key.endswith(suffix):
            return value
    return ""


QUEUE_URL = find("PREFLIGHT_QUEUE_", "_URL")
TABLE = find("PREFLIGHT_TABLE_", "_NAME")


class ConnectionPool:
    """Keeps connections to AWS open and hands them out, never more than `size` at once."""

    def __init__(self, size):
        self._slots = threading.BoundedSemaphore(size)
        self._idle = []
        self._lock = threading.Lock()

    def request(self, method, path, body, headers):
        self._slots.acquire()
        with self._lock:
            conn = self._idle.pop() if self._idle else http.client.HTTPConnection(ENDPOINT.hostname, ENDPOINT.port, timeout=TIMEOUT)
        try:
            conn.request(method, path, body=body, headers=headers)
            resp = conn.getresponse()
            data = resp.read()
        except Exception:
            conn.close()
            self._slots.release()
            raise
        with self._lock:
            self._idle.append(conn)
        self._slots.release()
        return resp.status, data


pool = ConnectionPool(POOL_MAX)


def auth(service):
    return f"AWS4-HMAC-SHA256 Credential=test/20260101/{REGION}/{service}/aws4_request, SignedHeaders=host, Signature=local"


def sqs_send(body):
    form = urllib.parse.urlencode({"Action": "SendMessage", "QueueUrl": QUEUE_URL, "MessageBody": body, "Version": "2012-11-05"})
    status, _ = pool.request("POST", "/", form, {"Authorization": auth("sqs"), "Content-Type": "application/x-www-form-urlencoded"})
    if status >= 300:
        raise RuntimeError(f"queue answered {status}")


def ddb(target, payload):
    status, data = pool.request("POST", "/", json.dumps(payload), {"Authorization": auth("dynamodb"), "Content-Type": "application/x-amz-json-1.0", "X-Amz-Target": "DynamoDB_20120810." + target})
    if status >= 300:
        raise RuntimeError(f"table answered {status}")
    return json.loads(data or b"{}")


class Handler(BaseHTTPRequestHandler):
    def reply(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self.reply(200, {"ok": True}) if self.path == "/health" else self.reply(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/orders":
            return self.reply(404, {"error": "not found"})
        try:
            order = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))) or b"{}")
        except ValueError:
            return self.reply(400, {"error": "body must be JSON"})
        oid = uuid.uuid4().hex[:12]
        try:
            if TABLE:
                ddb("PutItem", {"TableName": TABLE, "Item": {"id": {"S": oid}, "item": {"S": str(order.get("item", ""))}, "qty": {"N": str(int(order.get("qty", 1)))}}})
            if QUEUE_URL:
                sqs_send(json.dumps({"orderId": oid}))
        except Exception as e:  # noqa: BLE001
            return self.reply(502, {"error": "could not store the order", "detail": str(e)})
        self.reply(201, {"orderId": oid})

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
