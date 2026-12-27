"""The fleet services: the fleet API and the live map, on port 8080.

GET  /                          the live map
GET  /health                    200 while the services work, and when they last heard from the stream
GET  /vehicles                  the last position of every vehicle, with its trail
GET  /vehicles/<id>             one vehicle, with what became of its latest commands
GET  /trips                     the latest trips, from the positions table. ?vehicle=<id> for one vehicle
GET  /alerts                    the latest alerts, from the alert history. ?vehicle=<id> for one vehicle
POST /vehicles/<id>/commands    {"action": "flash_lights"} puts a command for the vehicle in the commands queue

The positions come from the telemetry stream and are kept in memory (live.py). After a restart the last minutes are read from
the stream again, and vehicles that were quiet for longer come from the positions table.

The HTTP server is the one of the Python standard library. It is enough for a sample; the README says what to put in its place.
"""
import json
import os
import pathlib
import threading
import time
import urllib.parse
import uuid
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import fleet
from live import Live
from stream import StreamAway, StreamReader, arrived_ms

STREAM, POSITIONS_TABLE, ALERTS_TABLE, COMMANDS_QUEUE_URL = fleet.needs(
    os.environ, "TELEMETRY_STREAM", "POSITIONS_TABLE", "ALERTS_TABLE", "COMMANDS_QUEUE_URL")
PORT = 8080
LOOK_BACK_SECONDS = 600     # how much of the stream is read again after a start
COMMAND_LIVES_SECONDS = 60  # a command that a vehicle did not get by then is worth nothing any more
LATEST = 50                 # trips and alerts in one answer

PAGE = {f"/{file.name}": (kind, file.read_bytes()) for file in sorted((pathlib.Path(__file__).parent / "page").iterdir())
        for ending, kind in ((".html", "text/html"), (".css", "text/css"), (".js", "text/javascript"), (".svg", "image/svg+xml"))
        if file.suffix == ending}


class Table:
    """The items of a table whose id starts with a word. Asked again at most every two seconds, however many people look."""

    def __init__(self, dynamodb, table, prefix):
        self.dynamodb, self.table, self.prefix = dynamodb, table, prefix
        self.lock, self.items, self.error, self.read_at = threading.Lock(), [], None, None

    def read(self):
        with self.lock:
            if self.read_at is None or time.monotonic() - self.read_at > 2:
                try:
                    self.items, self.error = self._scan(), None
                except Exception as error:  # those who waited for the same answer get the same error, not a wait of their own
                    self.error = error
                self.read_at = time.monotonic()
            if self.error:
                raise self.error
            return self.items

    def _scan(self):
        # The table has no key but id, so this reads all of it. The README says what to change for a real fleet.
        items, more = [], {}
        while True:
            answer = self.dynamodb.scan(TableName=self.table, FilterExpression="begins_with(id, :prefix)",
                                        ExpressionAttributeValues={":prefix": {"S": self.prefix}}, **more)
            items += [fleet.from_item(item) for item in answer["Items"]]
            if not answer.get("LastEvaluatedKey"):
                return items
            more = {"ExclusiveStartKey": answer["LastEvaluatedKey"]}


class Services:
    """Everything a request can ask for. Knows nothing of HTTP."""

    def __init__(self, dynamodb, sqs):
        self.sqs = sqs
        self.live = Live()
        self.positions = Table(dynamodb, POSITIONS_TABLE, "position#")
        self.trips = Table(dynamodb, POSITIONS_TABLE, "trip#")
        self.alerts = Table(dynamodb, ALERTS_TABLE, "alert#")
        self.heard_at = None  # when the stream last answered
        self.reading = None   # the thread that reads it

    def start(self, reader, stop):
        self.reading = threading.Thread(target=self.follow, args=(reader, stop), daemon=True)
        self.reading.start()

    def follow(self, reader, stop):
        """Reads the stream until stop is set."""
        filled = False
        while not stop.is_set():
            pause = 5
            try:
                if not filled:
                    for position in self.positions.read():
                        self.live.take_position(position)
                    filled = True
            except Exception as error:  # the stream goes on without the table, and this is tried again
                fleet.log("the positions table cannot be read, trying again", error=fleet.cause(error))
            try:
                for record in reader.read():
                    self.take(record)
                self.heard_at, pause = time.monotonic(), reader.pause()
            except StreamAway as error:
                fleet.log("the stream cannot be read, trying again", error=str(error))
            stop.wait(pause)

    def take(self, record):
        try:
            self.live.take(fleet.read_message(record["Data"], arrived_ms(record), record["PartitionKey"]))
        except fleet.Unreadable:
            pass  # the position writer keeps these

    def health(self):
        """Not healthy is only what a restart can cure. While the stream does not answer, the last positions are still worth
        showing, so that is said and nothing more."""
        return {"ok": self.reading.is_alive(), "stream_answered_seconds_ago": self.heard_ago()}

    def heard_ago(self):
        return None if self.heard_at is None else round(time.monotonic() - self.heard_at)

    def latest(self, table, by, vehicle):
        items = [item for item in table.read() if vehicle is None or item.get("vehicle") == vehicle]
        items.sort(key=lambda item: (item.get(by, 0), item["id"]), reverse=True)
        return items[:LATEST]

    def command(self, vehicle, action):
        now = fleet.now_ms()
        command = {"kind": "command", "id": str(uuid.uuid4()), "vehicle": vehicle, "action": action, "issued_at": now,
                   "expires_at": now + COMMAND_LIVES_SECONDS * 1000}
        self.sqs.send_message(QueueUrl=COMMANDS_QUEUE_URL, MessageBody=json.dumps(command))
        self.live.asked(command)
        fleet.log("command accepted", command=command["id"], action=action)
        return command


class Refused(Exception):
    def __init__(self, status, words):
        super().__init__(words)
        self.status = status


class Handler(BaseHTTPRequestHandler):
    services = None  # set by main
    protocol_version = "HTTP/1.1"
    timeout = 30  # seconds a connection may be silent

    def version_string(self):
        return "fleet"  # not which Python this is

    def do_GET(self):
        self.answer(self.get)

    def do_POST(self):
        self.answer(self.post)

    def get(self, path, query):
        now, vehicle = fleet.now_ms(), query.get("vehicle", [None])[0]
        if path == "/":
            path = "/index.html"
        if path in PAGE:
            return 200, *PAGE[path]
        if path == "/health":
            health = self.services.health()
            return (200 if health["ok"] else 503), health
        if path == "/vehicles":
            return 200, {"now": now, "stream_answered_seconds_ago": self.services.heard_ago(), "actions": fleet.ACTIONS,
                         "vehicles": self.services.live.vehicles(now)}
        if path == "/trips":
            return 200, {"now": now, "trips": self.services.latest(self.services.trips, "started_at", vehicle)}
        if path == "/alerts":
            return 200, {"now": now, "alerts": self.services.latest(self.services.alerts, "at", vehicle)}
        if path.startswith("/vehicles/"):
            found = self.services.live.vehicle(path.removeprefix("/vehicles/"), now)
            if found:
                return 200, {"now": now, "vehicle": found}
            raise Refused(404, "No position of such a vehicle was seen yet.")
        raise Refused(404, "There is nothing here.")

    def post(self, path, query):
        parts = path.split("/")
        if len(parts) != 4 or parts[1] != "vehicles" or parts[3] != "commands":
            raise Refused(404, "There is nothing here.")
        # Another web page can make a browser send a form, but not JSON.
        if self.headers.get_content_type() != "application/json":
            raise Refused(415, "Send the command as application/json.")
        try:
            length = int(self.headers.get("Content-Length", ""))
        except ValueError:
            raise Refused(411, "Say how long the command is.") from None
        if not 0 < length <= 1000:
            raise Refused(413, "A command is at most 1000 bytes.")
        try:
            wanted = json.loads(self.rfile.read(length))
        except (ValueError, RecursionError):
            raise Refused(400, "The command is not JSON.") from None
        self.body_read = True
        action = wanted.get("action") if isinstance(wanted, dict) else None
        if not isinstance(action, str) or action not in fleet.ACTIONS:
            raise Refused(400, "action has to be one of: " + ", ".join(fleet.ACTIONS) + ".")
        if self.services.live.vehicle(parts[2], fleet.now_ms()) is None:
            raise Refused(404, "No position of such a vehicle was seen yet.")
        command = self.services.command(parts[2], action)
        return 202, {"id": command["id"], "state": "waiting", "expires_at": command["expires_at"]}

    def answer(self, work):
        self.body_read = self.command == "GET"
        try:
            path, _, query = self.path.partition("?")
            status, *body = work(path, urllib.parse.parse_qs(query))
        except Refused as refused:
            status, body = refused.status, [{"error": str(refused)}]
        except Exception as error:  # the log says what it was, the person only that it did not work
            fleet.log("a request failed", method=self.command, error=fleet.cause(error))
            status, body = 503, [{"error": "This does not work right now. Try again in a moment."}]
        kind, data = body if len(body) == 2 else ("application/json", json.dumps(body[0]).encode())
        if not self.body_read:
            self.close_connection = True  # what is left of the body would be taken for the next request
        self.send_response(status)
        self.send_header("Content-Type", kind + "; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        # Nothing from another address, no script in the page itself, and no other page may show this one in a frame.
        self.send_header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
        if self.close_connection:
            self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_):
        pass  # the addresses of the people who look do not belong in the log


class Server(ThreadingHTTPServer):
    daemon_threads = True  # a browser that keeps its connection open does not hold up the end
    request_queue_size = 64


def main():
    stop = fleet.stop_when_told()
    services = Handler.services = Services(fleet.client("dynamodb"), fleet.client("sqs"))
    reader = StreamReader(fleet.client("kinesis"), STREAM, ShardIteratorType="AT_TIMESTAMP",
                          Timestamp=datetime.fromtimestamp(time.time() - LOOK_BACK_SECONDS, timezone.utc))
    services.start(reader, stop)
    server = Server(("", PORT), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    fleet.log("the fleet services are open", port=PORT)
    stop.wait()
    server.shutdown()  # no new requests; those under way get a moment
    time.sleep(0.5)
    fleet.log("stopped")


if __name__ == "__main__":
    main()
