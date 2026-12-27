"""A plain reader of a Kinesis stream: it reads every shard and remembers in memory where it is.

This is enough for a sample. A larger fleet takes the Kinesis Client Library or Flink, which share the shards between several
machines, keep the place in a store of their own and can read with a speed of their own (enhanced fan-out).
"""
import time

import fleet

LOOK_FOR_SHARDS_EVERY = 60  # seconds
RECORDS_AT_ONCE = 1000


class StreamAway(Exception):
    """The stream did not answer. The reader stays where it is: ask again after a while."""


class Place:
    """Where the reader is in one shard."""

    def __init__(self, start):
        self.start = start      # how to begin, for as long as nothing was read
        self.iterator = None
        self.last = None        # the sequence number of the last record that was read
        self.finished = False   # a closed shard that was read to its end


class StreamReader:
    def __init__(self, kinesis, stream, **start):
        """start is how to begin in the shards that are there now, as GetShardIterator takes it, for example
        ShardIteratorType="TRIM_HORIZON". Shards that come later are read from their first record."""
        self.kinesis, self.stream, self.start = kinesis, stream, start
        self.places = {}
        self.parents = {}
        self.looked_at = None
        self.behind = False  # whether the stream had more than the last round took

    def read(self):
        """One round over all shards: their next records, those of one shard in order.

        A shard for which AWS does not answer does not hold up the others: StreamAway comes after their records, and the next
        round asks for it again."""
        if self.looked_at is None or time.monotonic() - self.looked_at > LOOK_FOR_SHARDS_EVERY:
            self._look_for_shards()
        self.behind, away = False, None
        for shard, place in self.places.items():
            if place.finished or not self._parents_done(shard):
                continue
            try:
                records = self._read_shard(shard, place)
            except StreamAway as error:
                away = error
                continue
            yield from records
        if away:
            raise away

    def pause(self):
        """Seconds to wait before the next round. A shard can be read five times a second, by all its readers together."""
        return 0.25 if self.behind else 1

    def _look_for_shards(self):
        start = self.start if self.looked_at is None else {"ShardIteratorType": "TRIM_HORIZON"}
        found, more = [], {"StreamName": self.stream}
        while more:
            answer = self._ask(self.kinesis.list_shards, **more)
            found += answer["Shards"]
            more = {"NextToken": answer["NextToken"]} if answer.get("NextToken") else None
        for shard in found:
            self.places.setdefault(shard["ShardId"], Place(start))
            self.parents[shard["ShardId"]] = [shard.get("ParentShardId"), shard.get("AdjacentParentShardId")]
        # A shard that is gone from the stream has nothing left to read.
        there = {shard["ShardId"] for shard in found}
        self.places = {shard: place for shard, place in self.places.items() if shard in there}
        self.looked_at = time.monotonic()

    def _parents_done(self, shard):
        """When a shard is split in two, the older records are in the old one. Reading that first keeps the order."""
        return all(parent not in self.places or self.places[parent].finished for parent in self.parents[shard])

    def _read_shard(self, shard, place):
        if place.iterator is None:
            begin = place.start if place.last is None else {
                "ShardIteratorType": "AFTER_SEQUENCE_NUMBER", "StartingSequenceNumber": place.last}
            place.iterator = self._ask(self.kinesis.get_shard_iterator, StreamName=self.stream, ShardId=shard, **begin)["ShardIterator"]
        try:
            answer = self._ask(self.kinesis.get_records, ShardIterator=place.iterator, Limit=RECORDS_AT_ONCE)
        except StreamAway as away:
            if isinstance(away.__cause__, self.kinesis.exceptions.ExpiredIteratorException):
                place.iterator = None  # after five minutes. The next round takes a new one at the same place
            raise
        if answer["Records"]:
            place.last = answer["Records"][-1]["SequenceNumber"]
        place.iterator = answer.get("NextShardIterator")
        place.finished = place.iterator is None
        self.behind = self.behind or answer.get("MillisBehindLatest", 0) > 0
        return answer["Records"]

    @staticmethod
    def _ask(call, **what):
        try:
            return call(**what)
        except Exception as error:
            raise StreamAway(fleet.cause(error)) from error


def arrived_ms(record):
    return int(record["ApproximateArrivalTimestamp"].timestamp() * 1000)
