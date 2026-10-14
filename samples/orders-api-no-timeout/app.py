"""The orders service WITH A SEEDED DEFECT: calls to AWS have no timeout.

Same as samples/orders-api except that it waits forever for a slow dependency. It exists so the
local fault test has a real defect to confirm; the correct version is the control.

POST /orders  {"item": "...", "qty": 2}  stores the order in the orders table and puts a message
                                         for the fulfilment worker on the orders queue.
GET  /orders/<id>                        reads an order back from the table.
GET  /health                             answers 200.

It uses only the Python standard library and talks to AWS over plain HTTP, so the image needs no
pip install. Preflight starts it with AWS_ENDPOINT_URL pointing at the local AWS (Floci), dummy
credentials, and one variable per resource it is connected to on the canvas:
PREFLIGHT_QUEUE_<NAME>_URL and PREFLIGHT_TABLE_<NAME>_NAME.
"""
import json
import os
import urllib.parse
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ENDPOINT = os.environ.get("AWS_ENDPOINT_URL", "http://localhost:4566").rstrip("/")
REGION = os.environ.get("AWS_REGION", "us-east-1")
TIMEOUT = None  # DELIBERATELY no timeout on calls to AWS: this copy exists to be caught by the code analysis and the fault test


def find(prefix, suffix):
    for key, value in os.environ.items():
        if key.startswith(prefix) and key.endswith(suffix):
            return value
    return ""


QUEUE_URL = find("PREFLIGHT_QUEUE_", "_URL")
TABLE = find("PREFLIGHT_TABLE_", "_NAME")


def aws_auth(service):
    # Floci accepts any well-formed signature; real AWS would not. The credentials are dummies.
    return f"AWS4-HMAC-SHA256 Credential=test/20260101/{REGION}/{service}/aws4_request, SignedHeaders=host, Signature=local"


def sqs_send(body):
    data = urllib.parse.urlencode({"Action": "SendMessage", "QueueUrl": QUEUE_URL, "MessageBody": body, "Version": "2012-11-05"}).encode()
    req = urllib.request.Request(ENDPOINT + "/", data=data, headers={"Authorization": aws_auth("sqs"), "Content-Type": "application/x-www-form-urlencoded"})
    # QueueUrl comes back as http://localhost:4566/... from Floci; the request goes to ENDPOINT.
    urllib.request.urlopen(req, timeout=TIMEOUT).read()


def ddb(target, payload):
    req = urllib.request.Request(
        ENDPOINT + "/", data=json.dumps(payload).encode(),
        headers={"Authorization": aws_auth("dynamodb"), "Content-Type": "application/x-amz-json-1.0", "X-Amz-Target": "DynamoDB_20120810." + target})
    return json.loads(urllib.request.urlopen(req, timeout=TIMEOUT).read() or b"{}")


class Handler(BaseHTTPRequestHandler):
    def reply(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/health":
            return self.reply(200, {"ok": True})
        if self.path.startswith("/orders/") and TABLE:
            oid = self.path.rsplit("/", 1)[1]
            try:
                item = ddb("GetItem", {"TableName": TABLE, "Key": {"id": {"S": oid}}}).get("Item")
            except Exception as e:  # noqa: BLE001 - report any AWS failure as a 502
                return self.reply(502, {"error": "table unreachable", "detail": str(e)})
            return self.reply(200 if item else 404, {"order": item})
        self.reply(404, {"error": "not found"})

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

    def log_message(self, *args):  # quiet: the container log is for errors
        pass


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
