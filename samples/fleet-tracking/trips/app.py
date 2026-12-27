"""Trips and driving: finds the trips of the vehicles, harsh braking and speeding, in the telemetry stream.

On AWS this box of the design is an Apache Flink application. This is not Flink: it is a plain reader of the stream in one
container, with the same logic (driving.py), so that the design can be tried without a cluster. What Flink adds is in the
README: a saved state, several machines, and waiting for positions that arrive late.

It writes each trip to the positions table, never the current position, and puts what happened on the event bus: Trip started,
Trip ended, Harsh braking, Speeding.

Where it is in the stream is only in memory. After a restart it reads the stream again from the first record that is still
there and finds the same trips with the same events. The table says how many events of a trip were told already ("told"), so
none is told twice, and those that happened during the restart are still told. Only when it stops between telling and noting
that down is one event told twice.

A stream keeps its records for a day at first. When a trip began before the first record that is still there, the table is asked
how far that trip was, and the reading goes on from there.
"""
import json
import os
import time
from datetime import datetime, timezone

import fleet
from driving import Driving
from stream import StreamAway, StreamReader, arrived_ms

STREAM, TABLE, BUS = fleet.needs(os.environ, "TELEMETRY_STREAM", "POSITIONS_TABLE", "EVENT_BUS")
SPEED_LIMIT_KMH = float(os.environ.get("SPEED_LIMIT_KMH") or 80)  # one limit for all roads: the sample has no map of them
SAVE_EVERY = 10  # seconds between two writes of a trip that is under way


class Stopped(Exception):
    """The container was asked to stop while it waited for AWS."""


class Trips:
    def __init__(self, dynamodb, events, stop):
        self.dynamodb, self.events, self.stop = dynamodb, events, stop
        self.driving = Driving(SPEED_LIMIT_KMH)
        self.unsaved = {}  # trip id -> trip that changed since it was written
        self.written = {}  # trip id -> when it was last written, for the trips under way
        self.told = {}     # trip id -> how many of its events are on the bus, for the trips under way
        self.earlier = None  # vehicle -> its trips that were in the table at the start

    def take(self, record):
        try:
            message = fleet.read_message(record["Data"], arrived_ms(record), record["PartitionKey"])
        except fleet.Unreadable:
            return  # the position writer keeps these
        if message["kind"] != "telemetry":
            return
        if message["vehicle"] not in self.driving.last_at:
            self.resume(message["vehicle"], message["at"])
        for trip, events in self.driving.position(message):
            self.unsaved[trip.id] = trip
            if events:
                self.tell(trip, events)
                self.save(trip)

    def resume(self, vehicle, at):
        """Called with the first position of a vehicle. Goes on with the trip that the table has for that moment, if there is one."""
        if self.earlier is None:
            self.earlier = {}
            for item in self.patiently(self.trips_in_table):
                self.earlier.setdefault(item["vehicle"], []).append(item)
        for item in self.earlier.pop(vehicle, []):
            if item["started_at"] < at and (at <= item["last_at"] or item["state"] == "under way"):
                self.driving.resume(item, item["told"])
                if item["state"] == "under way":
                    self.told[item["id"]], self.written[item["id"]] = item["told"], time.monotonic()

    def trips_in_table(self):
        # The table has no key but id, so this reads all of it, once for each start.
        items, more = [], {}
        while True:
            answer = self.dynamodb.scan(TableName=TABLE, FilterExpression="begins_with(id, :prefix)",
                                        ExpressionAttributeValues={":prefix": {"S": "trip#"}}, **more)
            items += [fleet.from_item(item) for item in answer["Items"]]
            if not answer.get("LastEvaluatedKey"):
                return items
            more = {"ExclusiveStartKey": answer["LastEvaluatedKey"]}

    def tell(self, trip, events):
        if trip.id not in self.told:
            self.told[trip.id] = self.patiently(self.told_before, trip)
        new = [event for event in events if event["number"] > self.told[trip.id]]
        while new:
            new = self.patiently(self.put, new)
        self.told[trip.id] = max(self.told[trip.id], events[-1]["number"])

    def told_before(self, trip):
        stored = self.dynamodb.get_item(TableName=TABLE, Key={"id": {"S": trip.id}}, ConsistentRead=True).get("Item")
        return fleet.from_item(stored).get("told", 0) if stored else 0

    def put(self, events):
        """Puts the events on the bus and returns those that the bus did not take."""
        answer = self.events.put_events(Entries=[{
            "Source": "fleet.trips", "DetailType": event["type"], "Detail": json.dumps(event["detail"]), "EventBusName": BUS,
            "Time": datetime.fromtimestamp(event["detail"]["at"] / 1000, timezone.utc)} for event in events])
        left = [event for event, result in zip(events, answer["Entries"]) if not result.get("EventId")]
        fleet.log("events told", types=[event["type"] for event in events if event not in left], refused=len(left))
        if len(left) == len(events):
            raise RuntimeError("the event bus took none of the events")
        return left

    def save(self, trip):
        self.patiently(self.write, trip)
        self.unsaved.pop(trip.id, None)
        if trip.ended_at:
            self.written.pop(trip.id, None)
            self.told.pop(trip.id, None)
        else:
            self.written[trip.id] = time.monotonic()

    def write(self, trip):
        item = fleet.to_item({"id": trip.id, **trip.summary(), "told": self.told[trip.id]})
        try:
            # While the stream is read again after a restart, a trip passes through states that are older than the stored one.
            self.dynamodb.put_item(TableName=TABLE, Item=item, ConditionExpression="attribute_not_exists(id) OR last_at <= :last_at",
                                   ExpressionAttributeValues={":last_at": item["last_at"]})
        except self.dynamodb.exceptions.ConditionalCheckFailedException:
            pass

    def save_due(self, all_of_them=False):
        """Writes the trips under way that were not written for a while, so that the map shows how far they are."""
        for trip in list(self.unsaved.values()):
            if all_of_them or time.monotonic() - self.written[trip.id] >= SAVE_EVERY:
                self.save(trip)

    def patiently(self, step, *args):
        """Does one step with AWS, and does it again until it works. Nothing found in the stream is lost while AWS is away."""
        wait = 1
        while True:
            try:
                return step(*args)
            except Exception as error:  # whatever it is, the answer is to wait and try again
                fleet.log("AWS did not take it, trying again", step=step.__name__, error=fleet.cause(error), wait_seconds=wait)
            if self.stop.wait(wait):
                raise Stopped
            wait = min(wait * 2, 30)


def main():
    stop = fleet.stop_when_told()
    reader = StreamReader(fleet.client("kinesis"), STREAM, ShardIteratorType="TRIM_HORIZON")
    trips = Trips(fleet.client("dynamodb"), fleet.client("events"), stop)
    fleet.log("reading the telemetry stream", speed_limit_kmh=SPEED_LIMIT_KMH)
    try:
        while not stop.is_set():
            try:
                for record in reader.read():
                    trips.take(record)
                trips.save_due()
                pause = reader.pause()
            except StreamAway as error:
                fleet.log("the stream cannot be read, trying again", error=str(error))
                pause = 5
            stop.wait(pause)
        trips.save_due(all_of_them=True)
    except Stopped:
        pass
    fleet.log("stopped", positions_ignored=trips.driving.ignored)


if __name__ == "__main__":
    main()
