"""The alert handler: keeps every alert in the alert history and tells people about it.

A Lambda function that the alerts queue starts. A message is an event from the event bus. The rule of the bus passes on every
event, so the ones that are no alert, such as "Trip started", are left alone.

Three steps for each alert: store it as new, publish it to the topic for people, mark it as sent. When the function stops half
way, the queue delivers the message again. An alert that is stored but not marked as sent is then published once more: better
twice than never. An alert that is marked as sent is done.

A message that cannot be read makes the function fail after the others are done, so that the queue keeps the message, or moves
it to its queue for failed ones after a few tries.
"""
import json
import os
import re

import fleet

TABLE, TOPIC_ARN = fleet.needs(os.environ, "ALERTS_TABLE", "ALERTS_TOPIC_ARN")

dynamodb = fleet.client("dynamodb")
sns = fleet.client("sns")

# The events that are an alert: the numbers each one brings, and what people read.
ALERTS = {
    "Harsh braking": (("from_kmh", "to_kmh", "seconds"),
                      "{vehicle} braked hard: from {from_kmh:.0f} to {to_kmh:.0f} km/h in {seconds:.1f} seconds."),
    "Speeding": (("speed_kmh", "limit_kmh"), "{vehicle} drives {speed_kmh:.0f} km/h where {limit_kmh:.0f} is allowed."),
}
EVENT_ID = re.compile(r"[A-Za-z0-9-]{1,64}")


def handler(event, context):
    done, no_alert, unread = 0, 0, []
    for record in event["Records"]:
        try:
            alert = read(record["body"])
        except fleet.Unreadable as reason:
            unread.append(record["messageId"])
            fleet.log("message cannot be read", message_id=record["messageId"], reason=str(reason))
            continue
        if alert is None:
            no_alert += 1
            continue
        handle(alert)
        done += 1
    fleet.log("batch done", records=len(event["Records"]), alerts=done, no_alert=no_alert, unreadable=len(unread))
    if unread:
        raise RuntimeError(f"{len(unread)} of {len(event['Records'])} messages cannot be read: " + ", ".join(unread))


def read(body):
    """The alert in a message, or None when the event is no alert."""
    try:
        event = json.loads(body)
    except (ValueError, RecursionError):
        raise fleet.Unreadable("it is not JSON") from None
    if not isinstance(event, dict) or not isinstance(event.get("detail-type"), str):
        raise fleet.Unreadable("it is not an event")
    if event["detail-type"] not in ALERTS:
        return None
    if not isinstance(event.get("id"), str) or not EVENT_ID.fullmatch(event["id"]):
        raise fleet.Unreadable("the event has no number")
    detail = event.get("detail")
    if not isinstance(detail, dict) or not fleet.is_vehicle(detail.get("vehicle")):
        raise fleet.Unreadable("the event does not say which vehicle")
    measured = {name: detail.get(name) for name in (*ALERTS[event["detail-type"]][0], "at", "lat", "lon")}
    if not all(fleet.is_number(value) for value in measured.values()):
        raise fleet.Unreadable("the event does not say what was measured")
    return {"id": "alert#" + event["id"], "type": event["detail-type"], "vehicle": detail["vehicle"], **measured}


def handle(alert):
    if store_as_new(alert) == "sent":
        fleet.log("alert was sent before", alert=alert["id"])
        return
    words = ALERTS[alert["type"]][1].format(**alert)
    sns.publish(TopicArn=TOPIC_ARN, Subject=alert["type"], Message=words + " The live map shows where.")
    dynamodb.update_item(TableName=TABLE, Key={"id": {"S": alert["id"]}}, UpdateExpression="SET #state = :sent, sent_at = :now",
                         ExpressionAttributeNames={"#state": "state"},
                         ExpressionAttributeValues={":sent": {"S": "sent"}, ":now": {"N": str(fleet.now_ms())}})
    fleet.log("alert sent", alert=alert["id"], type=alert["type"])


def store_as_new(alert):
    """Stores the alert unless it is there, and says how far it is: "new" or "sent"."""
    item = fleet.to_item({**alert, "state": "new", "stored_at": fleet.now_ms()})
    try:
        dynamodb.put_item(TableName=TABLE, Item=item, ConditionExpression="attribute_not_exists(id)")
        return "new"
    except dynamodb.exceptions.ConditionalCheckFailedException:
        stored = dynamodb.get_item(TableName=TABLE, Key={"id": item["id"]}, ConsistentRead=True)["Item"]
        return stored["state"]["S"]
