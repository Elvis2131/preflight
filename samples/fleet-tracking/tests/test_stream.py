import unittest
from unittest import mock

from standin import Client, ExpiredIteratorException, Failing

from stream import StreamAway, StreamReader


class Kinesis(Client):
    """A stream in memory. An iterator is the shard and how many of its records were read."""

    def __init__(self, **shards):
        super().__init__()
        self.shards = {name: list(records) for name, records in shards.items()}
        self.parents, self.closed, self.expired = {}, set(), False

    def list_shards(self, StreamName=None, NextToken=None):
        """One shard in a page. The next page is asked for with the token alone, as Kinesis wants it."""
        self.may_fail("list_shards")
        assert (StreamName is None) != (NextToken is None)
        names, n = sorted(self.shards), int(NextToken or 0)
        parent = {"ParentShardId": self.parents[names[n]]} if names[n] in self.parents else {}
        return {"Shards": [{"ShardId": names[n], **parent}], **({"NextToken": str(n + 1)} if n + 1 < len(names) else {})}

    def get_shard_iterator(self, StreamName, ShardId, ShardIteratorType, StartingSequenceNumber=None):
        begin = {"TRIM_HORIZON": 0, "LATEST": len(self.shards[ShardId]), "AFTER_SEQUENCE_NUMBER": int(StartingSequenceNumber or 0) + 1}
        return {"ShardIterator": (ShardId, begin[ShardIteratorType])}

    def get_records(self, ShardIterator, Limit):
        shard, n = ShardIterator
        self.may_fail("get_records " + shard)
        if self.expired:
            self.expired = False
            raise ExpiredIteratorException
        records = self.shards[shard][n:n + 2]
        end = n + len(records)
        done = shard in self.closed and end == len(self.shards[shard])
        return {"Records": [{"SequenceNumber": str(n + i), "Data": data} for i, data in enumerate(records)],
                "NextShardIterator": None if done else (shard, end), "MillisBehindLatest": len(self.shards[shard]) - end}


def rounds(reader, many=1):
    return "".join(record["Data"] for _ in range(many) for record in reader.read())


class Reading(unittest.TestCase):
    def test_reads_all_shards_and_goes_on_where_it_was(self):
        kinesis = Kinesis(a="abc", b="xy")
        reader = StreamReader(kinesis, "stream", ShardIteratorType="TRIM_HORIZON")
        self.assertEqual((rounds(reader), reader.behind), ("abxy", True))
        self.assertEqual((rounds(reader), reader.behind), ("c", False))
        kinesis.shards["a"].append("d")
        self.assertEqual(rounds(reader), "d")

    def test_an_iterator_that_expired_loses_nothing(self):
        kinesis = Kinesis(a="abc")
        reader = StreamReader(kinesis, "stream", ShardIteratorType="TRIM_HORIZON")
        self.assertEqual(rounds(reader), "ab")
        kinesis.expired = True
        with self.assertRaises(StreamAway):
            rounds(reader)
        self.assertEqual(rounds(reader), "c")

    def test_one_shard_that_does_not_answer_does_not_hold_up_the_other(self):
        kinesis = Kinesis(a="a", b="b")
        kinesis.fails["get_records a"] = 1
        reader, got = StreamReader(kinesis, "stream", ShardIteratorType="TRIM_HORIZON"), []
        with self.assertRaises(StreamAway) as away:
            for record in reader.read():
                got.append(record["Data"])
        self.assertIsInstance(away.exception.__cause__, Failing)
        self.assertEqual((got, rounds(reader)), (["b"], "a"))

    def test_new_shards_are_read_from_their_start_after_the_one_they_came_from(self):
        kinesis = Kinesis(a="abcd")
        reader = StreamReader(kinesis, "stream", ShardIteratorType="LATEST")
        self.assertEqual(rounds(reader), "")
        kinesis.shards["a"] += "efg"
        kinesis.shards["b"], kinesis.parents["b"] = list("xy"), "a"
        kinesis.closed.add("a")
        with mock.patch("stream.LOOK_FOR_SHARDS_EVERY", -1):
            self.assertEqual(rounds(reader, 3), "efgxy")


if __name__ == "__main__":
    unittest.main()
