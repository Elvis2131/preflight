"""The position writer: keeps the last position of every vehicle in the positions table.

A Lambda function that the telemetry stream starts with a batch of records. For each vehicle it stores the newest position of
the batch, and only when that is newer than the one in the table: a stream can deliver a record twice, and a vehicle sends old
positions after it had no signal. So the same batch can be handled again and again without harm.

A record that cannot be read goes to the queue for failed telemetry, with the reason and where it stands in the stream, and
does not hold up the others. When AWS does not answer, the whole batch fails and Lambda tries it again.
"""
import base64
import json
import os

import fleet

TABLE, UNREAD_QUEUE_URL = fleet.needs(os.environ, "POSITIONS_TABLE", "UNREAD_QUEUE_URL")

dynamodb = fleet.client("dynamodb")
sqs = fleet.client("sqs")


def handler(event, context):
    newest, unread, other = {}, [], 0
    records = event["Records"]
    for record in records:
        try:
            message = read(record["kinesis"])
        except fleet.Unreadable as reason:
            unread.append(note(record, str(reason)))
            continue
        if message["kind"] != "telemetry":
            other += 1  # commands and answers come by here too when the rule of IoT Core passes on every topic
            continue
        known = newest.get(message["vehicle"])
        if known is None or message["at"] > known["at"]:
            newest[message["vehicle"]] = message

    stored = sum(store(message) for message in newest.values())
    # The notes come last. Were they sent first and the table then failed, every new try would send them again.
    send(unread)
    fleet.log("batch done", records=len(records), stored=stored, already_newer=len(newest) - stored, other_kinds=other, unreadable=len(unread))


def read(kinesis):
    try:
        data = base64.b64decode(kinesis["data"], validate=True)
    except ValueError:
        raise fleet.Unreadable("it is not base64") from None
    return fleet.read_message(data, int(kinesis["approximateArrivalTimestamp"] * 1000), kinesis["partitionKey"])


def store(message):
    """Stores the position and says whether it was newer than the one in the table."""
    item = fleet.to_item({"id": "position#" + message["vehicle"], **{
        name: message[name] for name in ("vehicle", "at", "lat", "lon", "speed_kmh", "heading", "ignition")}})
    try:
        # AT is a reserved word in DynamoDB, so the name goes in under another one.
        dynamodb.put_item(TableName=TABLE, Item=item, ConditionExpression="attribute_not_exists(id) OR #at < :at",
                          ExpressionAttributeNames={"#at": "at"}, ExpressionAttributeValues={":at": item["at"]})
    except dynamodb.exceptions.ConditionalCheckFailedException:
        return False
    return True


def note(record, reason):
    """What a person needs to find the record: the stream still has it until its retention ends. The message itself stays out."""
    shard, _, number = record["eventID"].partition(":")
    return {
        "from": "position-writer",
        "reason": reason,
        "stream": record["eventSourceARN"],
        "shard": shard,
        "sequence_number": number,
        "arrived_at": int(record["kinesis"]["approximateArrivalTimestamp"] * 1000),
    }


def send(notes):
    for start in range(0, len(notes), 10):  # SQS takes ten at a time
        batch = notes[start:start + 10]
        answer = sqs.send_message_batch(QueueUrl=UNREAD_QUEUE_URL, Entries=[
            {"Id": str(i), "MessageBody": json.dumps(one)} for i, one in enumerate(batch)])
        if answer.get("Failed"):
            raise RuntimeError(f"{len(answer['Failed'])} of {len(batch)} notes did not reach the queue for failed telemetry")
