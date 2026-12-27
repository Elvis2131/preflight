"""Drives one vehicle through the whole system and proves each step. Ends with 1 when a step did not work.

It needs what a person has: the address of Floci (AWS_ENDPOINT_URL) and the one of the fleet API (FLEET_API). Streams, queues
and tables it finds itself, by asking Floci. It adds one vehicle, CHECK-1, with a short trip and an alert, and deletes nothing.

Each step says one of three things:
    ok       it is as it should be
    MISSING  it is not there yet, and the wait is over. Something did not run, did not answer, or is slow. The line says where to look
    WRONG    it is there and is not what it should be. Something ran and has a mistake
"""
import argparse
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid
from urllib.parse import quote

import fleet
import floci
from unit import Unit

VEHICLE = "CHECK-1"
PLACE = {"lat": 53.3438, "lon": -6.2546}


class Missing(Exception):
    pass


class Wrong(Exception):
    pass


class Check:
    def __init__(self, floci_address, api, patience):
        self.floci_address, self.api, self.patience = floci_address, api, patience
        self.failed = 0
        self.received = {}  # commands that reached the vehicle
        self.last_at = 0

    # --- Saying what was found ----------------------------------------------------------------------------------------

    def step(self, words, work):
        """Runs one step and returns what it found, or None when it failed."""
        began = time.monotonic()
        try:
            found = work()
        except Missing as error:
            self.failed += 1
            print(f"MISSING  {words}\n         {error}", flush=True)
        except Wrong as error:
            self.failed += 1
            print(f"WRONG    {words}\n         {error}", flush=True)
        except Exception as error:  # one call that failed does not end the check
            self.failed += 1
            print(f"MISSING  {words}\n         The check could not go on here ({fleet.cause(error)}). Is Floci still running?", flush=True)
        else:
            print(f"ok       {words}  ({time.monotonic() - began:.1f} s)", flush=True)
            return found if found is not None else True
        return None

    def skipped(self, words, why):
        self.failed += 1
        print(f"MISSING  {words}\n         Not tried: {why}", flush=True)

    def wait_for(self, look, where):
        """Asks look() again and again until it finds something. where() says what to look at when it never does."""
        end = time.monotonic() + self.patience
        while True:
            found = look()
            if found is not None:
                return found
            if time.monotonic() > end:
                raise Missing(f"Not there after {self.patience} seconds. {where()}")
            time.sleep(0.5)

    # --- Asking -------------------------------------------------------------------------------------------------------

    def ask_api(self, path, body=None):
        """The status and the answer of the fleet API."""
        request = urllib.request.Request(self.api + path, data=json.dumps(body).encode() if body else None,
                                         headers={"Content-Type": "application/json"} if body else {})
        try:
            with urllib.request.urlopen(request, timeout=20) as answer:
                return answer.status, json.load(answer)
        except urllib.error.HTTPError as error:
            try:
                return error.code, json.load(error)
            except ValueError:
                return error.code, {"error": "no JSON"}
        except (OSError, ValueError) as error:
            raise Missing(f"{self.api} does not answer ({type(error).__name__}). Is the container of the fleet services running?") from None

    def on_the_map(self):
        status, answer = self.ask_api(f"/vehicles/{VEHICLE}")
        return answer["vehicle"] if status == 200 else None

    def from_api(self, name):
        status, answer = self.ask_api(f"/{name}?vehicle={VEHICLE}")
        return answer[name] if status == 200 else []

    def stored_position(self):
        """The item of the vehicle, from the table that has one. The tables are found by asking, so no name has to be given."""
        newest = None
        for table in [table for page in self.dynamodb.get_paginator("list_tables").paginate() for table in page["TableNames"]]:
            try:
                item = self.dynamodb.get_item(TableName=table, Key={"id": {"S": f"position#{VEHICLE}"}}, ConsistentRead=True).get("Item")
            except self.dynamodb.exceptions.ClientError:
                continue  # a table with another key
            if item and (newest is None or fleet.from_item(item)["at"] > newest["at"]):
                newest = fleet.from_item(item)
        return newest

    def messages_in(self, queue_url):
        """What is in a queue, without taking anything out: an address that Floci has and AWS has not."""
        region = os.environ["AWS_REGION"]
        request = urllib.request.Request(f"{self.floci_address}/_aws/sqs/messages?QueueUrl={quote(queue_url, safe='')}", headers={
            "Authorization": f"AWS4-HMAC-SHA256 Credential=test/20260101/{region}/sqs/aws4_request, SignedHeaders=host, Signature=local"})
        with urllib.request.urlopen(request, timeout=20) as answer:
            return [message["Body"] for message in json.load(answer)["messages"]]

    def trigger(self, *words):
        """What is known about the trigger of the function whose name has one of these words, for a line about what to look at."""
        try:
            found = [m for page in self.functions.get_paginator("list_event_source_mappings").paginate() for m in page["EventSourceMappings"]
                     if any(word in m.get("FunctionArn", "").lower().replace("_", "-") for word in words)]
        except Exception:  # only a hint; the step has failed for another reason
            found = []
        if not found:
            return f"Floci knows no trigger of a function with the name {words[0]}."
        if all(m.get("State") != "Enabled" for m in found):
            return f"The trigger of the function {words[0]} is switched off, so nothing starts it. Preflight says why where you built the design."
        # Not "docker logs": Floci removes the container of a function that runs too long or cannot start.
        name = found[0]["FunctionArn"].partition(":function:")[2].partition(":")[0]
        return f"The trigger of the function {words[0]} is on. Its log is in CloudWatch Logs of Floci, in the group /aws/lambda/{name}."

    # --- Driving ------------------------------------------------------------------------------------------------------

    def send(self, speed, ignition=True, at=None, **other):
        """Sends one position, a little further each time, and returns it."""
        if at is None:
            at = self.last_at = max(fleet.now_ms(), self.last_at + 1)
            PLACE["lat"] = round(PLACE["lat"] + speed / 3.6 / 111_320, 6)
        message = {"kind": "telemetry", "vehicle": VEHICLE, "at": at, **PLACE, "speed_kmh": speed, "heading": 0, "ignition": ignition, **other}
        self.unit.send("telemetry", message)
        return message

    # --- The steps ----------------------------------------------------------------------------------------------------

    def run(self):
        print(f"Checking Floci at {self.floci_address} and the fleet API at {self.api}, with a vehicle of its own, {VEHICLE}.\n", flush=True)
        if not self.step("Floci answers, and IoT Core passes messages on to a stream and a queue", self.find_wiring):
            return
        if not self.step("The fleet API answers", self.api_answers):
            return
        self.stop = threading.Event()
        relay = floci.CommandRelay({VEHICLE}, self.streams, self.stop)
        relay.start()
        self.unit = Unit(VEHICLE, on_command=self.told)
        self.unit.connect()
        try:
            if not self.step("The vehicle is connected and listens for commands", lambda: self.connected(relay)):
                return
            self.check_positions()
            self.check_trip()
            self.check_command()
        finally:
            self.unit.close()
            self.stop.set()

    def find_wiring(self):
        try:
            with urllib.request.urlopen(f"{self.floci_address}/_floci/health", timeout=10):
                pass
        except (OSError, ValueError) as error:
            raise Missing(f"No Floci answers there ({type(error).__name__}). Is it running, and is this its address?") from None
        self.dynamodb, self.kinesis, self.functions = fleet.client("dynamodb"), fleet.client("kinesis"), fleet.client("lambda")
        self.streams, self.queues = floci.wired("kinesis", "streamName"), floci.wired("sqs", "queueUrl")
        if not self.streams or not self.queues:
            raise Missing(f"There is no rule to a stream and to a queue in the Region {os.environ['AWS_REGION']}. Build the design first, "
                          "or name the Region it was built in with --region.")

    def api_answers(self):
        def look():
            status, answer = self.ask_api("/health")
            ago = answer.get("stream_answered_seconds_ago")
            return True if status == 200 and ago is not None and ago < 30 else None
        self.wait_for(look, lambda: "It is there, but does not read the stream. Look at the log of the fleet services.")

    def connected(self, relay):
        if not (self.unit.listening.wait(self.patience) and relay.ready.wait(self.patience)):
            raise Missing("Floci takes no MQTT over WebSocket on /mqtt. This sample was tried with Floci 2.2.0.")

    def check_positions(self):
        # Parked, so that a trip of an earlier check that was broken off ends here.
        first = self.send(0, ignition=False)

        def seen():
            shown = self.on_the_map()
            return shown if shown and shown["at"] >= first["at"] else None
        self.step("The live map shows the position", lambda: self.same(self.wait_for(
            seen, lambda: "The message is on its way from IoT Core over the stream to the fleet services. Look at the log of both."), first))

        def stored():
            item = self.stored_position()
            return item if item and item["at"] >= first["at"] else None
        is_stored = self.step("The position writer stored it in the table", lambda: self.same(self.wait_for(
            stored, lambda: self.trigger("position-writer")), first))

        self.send(90, at=first["at"] - 60_000, lat=round(PLACE["lat"] - 0.002, 6))
        nonsense = f"this is no JSON {uuid.uuid4()}"
        self.unit.send("telemetry", nonsense)
        # Both are in the same part of the stream, one after the other. So the older position is dealt with when this is kept.
        kept = self.step("A message that cannot be read is kept, with the reason and its place in the stream", lambda: self.wait_for(
            lambda: self.note_about(nonsense.encode(), first["at"]), lambda: self.trigger("position-writer")))
        words = "An older position that comes late does not replace the newer one"
        if is_stored and kept:
            self.step(words, lambda: (self.same(self.stored_position(), first), self.same(self.on_the_map(), first)) and None)
        else:
            self.skipped(words, "that needs the two steps before it.")

    @staticmethod
    def same(found, sent):
        if not found:
            raise Missing("The position was there and is gone.")
        different = [f"{name} is {found.get(name)!r} and was sent as {sent[name]!r}" for name in
                     ("at", "lat", "lon", "speed_kmh", "heading", "ignition") if found.get(name) != sent[name]]
        if different:
            raise Wrong("; ".join(different))

    def note_about(self, sent, since):
        """The note of the position writer about this message, found by reading the record it points to."""
        for queue in self.queues:
            for body in self.messages_in(queue):
                try:
                    note = json.loads(body)
                except ValueError:
                    continue
                if not isinstance(note, dict) or note.get("from") != "position-writer" or note["arrived_at"] < since - 60_000:
                    continue
                iterator = self.kinesis.get_shard_iterator(StreamName=note["stream"].split("/")[-1], ShardId=note["shard"],
                                                           ShardIteratorType="AT_SEQUENCE_NUMBER", StartingSequenceNumber=note["sequence_number"])
                records = self.kinesis.get_records(ShardIterator=iterator["ShardIterator"], Limit=1)["Records"]
                if records and records[0]["Data"] == sent:
                    if not note.get("reason"):
                        raise Wrong("the note has no reason")
                    return note
        return None

    def check_trip(self):
        # A second apart, as real ones. One is sent twice, and one arrives late with speed 0: neither is a braking.
        start = self.send(20)
        for speed in (45, 50, 50):
            time.sleep(1)
            fast = self.send(speed)
        self.unit.send("telemetry", fast)
        self.send(0, at=fast["at"] - 500)
        time.sleep(1)
        self.send(50)
        time.sleep(1)
        braked = self.send(12)
        time.sleep(1)
        end = self.send(0, ignition=False)

        def trip():
            return next((t for t in self.from_api("trips") if t["started_at"] == start["at"] and t["state"] == "ended"), None)

        def right_trip():
            found = self.wait_for(trip, lambda: "The trips container finds them, from the stream. Look at its log.")
            wanted = {"ended_at": end["at"], "max_speed_kmh": 50, "harsh_brakings": 1, "speedings": 0}
            different = [f"{name} is {found[name]} and has to be {value}" for name, value in wanted.items() if found[name] != value]
            if different:
                raise Wrong("; ".join(different))
        found = self.step("The trip was found, with one harsh braking and no false one", right_trip)

        def alerts():
            return [a for a in self.from_api("alerts") if a["at"] >= start["at"]] or None

        def told_people():
            there = alerts()
            return there if there and all(a["state"] == "sent" for a in there) else None

        def right_alert():
            there = self.wait_for(alerts, lambda: self.trigger("alert-handler") if found else "The trip was not found, so there is nothing to warn about.")
            if [(a["type"], a["at"], a["from_kmh"], a["to_kmh"]) for a in there] != [("Harsh braking", braked["at"], 50, 12)]:
                raise Wrong("the history has " + ", ".join(f"{a['type']} at {a['at']}" for a in there) + f", and has to have one Harsh braking at {braked['at']}")
            self.wait_for(told_people, lambda: "It is in the history, but not marked as sent to people. " + self.trigger("alert-handler"))
        self.step("The alert handler put it in the alert history once, and told people", right_alert)

    def told(self, command):
        self.received[command["id"]] = command
        self.unit.answer(command["id"])

    def check_command(self):
        def refuse():
            status, _ = self.ask_api(f"/vehicles/{VEHICLE}/commands", {"action": "open_the_roof"})
            self.is_status(status, 400)
        self.step("A command that nobody knows is refused", refuse)

        def give():
            status, answer = self.ask_api(f"/vehicles/{VEHICLE}/commands", {"action": "flash_lights"})
            self.is_status(status, 202)
            return answer["id"]
        command = self.step("The fleet API takes a command for the vehicle", give)
        if not command:
            return
        if not self.step("The command reached the vehicle", lambda: self.wait_for(
                lambda: self.received.get(command), lambda: self.trigger("command-sender"))):
            return

        def answered():
            shown = self.on_the_map() or {"commands": []}
            return next((c for c in shown["commands"] if c["id"] == command and c["state"] == "answered"), None)
        self.step("The answer of the vehicle is on the live map", lambda: self.wait_for(
            answered, lambda: "The answer goes from IoT Core over the stream to the fleet services. Look at their log.") and None)

    @staticmethod
    def is_status(status, wanted):
        if status == 503:  # it could not do it, mostly because AWS did not answer
            raise Missing("The fleet API answered that it does not work right now. Look at the log of the fleet services.")
        if status != wanted:
            raise Wrong(f"the fleet API answered with {status} and not with {wanted}")


def main():
    asked = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    asked.add_argument("--wait", type=int, default=60, help="seconds to wait for each step (default 60)")
    patience = asked.parse_args().wait
    address, api, _ = fleet.needs(os.environ, "AWS_ENDPOINT_URL", "FLEET_API", "AWS_REGION")
    check = Check(address.rstrip("/"), api.rstrip("/"), patience)
    check.run()
    print("\nEverything works." if not check.failed else f"\n{check.failed} of the steps did not work.")
    sys.exit(1 if check.failed else 0)


if __name__ == "__main__":
    main()
