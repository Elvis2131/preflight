"""Stand-ins for AWS, so that the tests need no account, no network and no boto3."""
import collections
import importlib.util
import itertools
import os
import pathlib
import sys
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent.parent
for folder in ("shared", "trips", "fleet-services", "vehicles"):
    sys.path.insert(0, str(HERE / folder))

import fleet  # noqa: E402  (the path to it is made above)

fleet.log = lambda *_, **__: None


class ConditionalCheckFailedException(Exception):
    pass


class ExpiredIteratorException(Exception):
    pass


class Failing(Exception):
    """AWS did not answer."""


class Client:
    """Fails the calls named in `fails`, as often as it says: client.fails["publish"] = 1."""

    def __init__(self):
        self.fails = collections.Counter()
        self.exceptions = mock.Mock(ConditionalCheckFailedException=ConditionalCheckFailedException,
                                    ExpiredIteratorException=ExpiredIteratorException)

    def may_fail(self, call):
        if self.fails[call] > 0:
            self.fails[call] -= 1
            raise Failing(call)


class DynamoDB(Client):
    def __init__(self):
        super().__init__()
        self.items = {}   # (table, id) -> item
        self.writes = 0

    def put_item(self, TableName, Item, ConditionExpression, ExpressionAttributeNames=None, ExpressionAttributeValues=None):
        self.may_fail("put_item")
        key = (TableName, Item["id"]["S"])
        there = self.items.get(key)
        newer = {
            "attribute_not_exists(id)": lambda: False,
            "attribute_not_exists(id) OR #at < :at": lambda: number(there, "at") < number(ExpressionAttributeValues, ":at"),
            "attribute_not_exists(id) OR last_at <= :last_at": lambda: number(there, "last_at") <= number(ExpressionAttributeValues, ":last_at"),
        }[ConditionExpression]
        if there and not newer():
            raise ConditionalCheckFailedException
        self.items[key] = Item
        self.writes += 1

    def get_item(self, TableName, Key, ConsistentRead):
        assert ConsistentRead
        self.may_fail("get_item")
        item = self.items.get((TableName, Key["id"]["S"]))
        return {"Item": item} if item else {}

    def update_item(self, TableName, Key, UpdateExpression, ExpressionAttributeNames, ExpressionAttributeValues):
        self.may_fail("update_item")
        assert UpdateExpression == "SET #state = :sent, sent_at = :now"
        self.items[(TableName, Key["id"]["S"])] |= {"state": ExpressionAttributeValues[":sent"], "sent_at": ExpressionAttributeValues[":now"]}

    def scan(self, TableName, FilterExpression, ExpressionAttributeValues, ExclusiveStartKey=None):
        """One item in a page, so that code that forgets the next page is found out."""
        self.may_fail("scan")
        names = sorted(id for table, id in self.items if table == TableName and (ExclusiveStartKey is None or id > ExclusiveStartKey))
        found = [self.items[TableName, id] for id in names[:1] if id.startswith(ExpressionAttributeValues[":prefix"]["S"])]
        return {"Items": found, **({"LastEvaluatedKey": names[0]} if len(names) > 1 else {})}

    def stored(self, table, id):
        item = self.items.get((table, id))
        return fleet.from_item(item) if item else None


def number(item, name):
    return float(item[name]["N"])


class Recorder(Client):
    """A client that remembers what it was asked to send: SQS, SNS and IoT Core."""

    def __init__(self):
        super().__init__()
        self.sent = []

    def _take(self, call, what):
        self.may_fail(call)
        self.sent.append(what)
        return {}

    def send_message(self, **what):
        return self._take("send_message", what)

    def send_message_batch(self, **what):
        return self._take("send_message_batch", what)

    def publish(self, **what):
        return self._take("publish", what)


class Events(Client):
    """An event bus that can refuse single events: bus.refuse = 1."""

    def __init__(self):
        super().__init__()
        self.taken, self.refuse, self.numbers = [], 0, itertools.count()

    def put_events(self, Entries):
        self.may_fail("put_events")
        results = []
        for entry in Entries:
            if self.refuse:
                self.refuse -= 1
                results.append({"ErrorCode": "ThrottlingException"})
            else:
                self.taken.append(entry)
                results.append({"EventId": str(next(self.numbers))})
        return {"Entries": results, "FailedEntryCount": sum("ErrorCode" in result for result in results)}


def load(part, clients, **environment):
    """The app.py of a part, with stand-ins for its clients and these variables in its environment."""
    with mock.patch.object(fleet, "client", lambda service: clients[service]), mock.patch.dict(os.environ, environment):
        spec = importlib.util.spec_from_file_location(part.replace("-", "_"), HERE / part / "app.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
    return module


def telemetry(vehicle="V-001", at=1_000_000, **other):
    return {"kind": "telemetry", "vehicle": vehicle, "at": at, "lat": 53.35, "lon": -6.26, "speed_kmh": 40, "heading": 90,
            "ignition": True, **other}
