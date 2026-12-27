# Fleet tracking platform

A sample of a larger distributed system: vehicles send their positions all day, dispatchers follow them on a live map,
plan jobs and send commands back, and people are warned when something happens. It has 28 services and 36 connections, two
zones and one Region. Open it from the list of samples as **Fleet tracking platform**.

Code for five of its boxes, and vehicles that drive around, are in [samples/fleet-tracking](../../samples/fleet-tracking/README.md).

The main flows. The drawing also has the two queues for alerts and commands that failed, the database password, and the
connections from the position writer to the telemetry that failed and from the fleet services to Location and the alert history.

```mermaid
flowchart LR
  car[Vehicles] <--> iot[IoT Core]
  iot --> stream[Kinesis stream]
  iot --> loc[Location]
  iot --> bad[SQS: telemetry that failed]
  stream --> writer[Lambda: position writer] --> pos[(DynamoDB: positions and trips)]
  stream --> flink[Flink: trips and driving] --> pos
  stream --> hose[Firehose] --> lake[(S3)] --> athena[Athena]
  stream --> eks[EKS: fleet services]
  flink --> bus[EventBridge]
  loc --> bus
  eks --> bus
  bus --> alerts[SQS: alerts] --> handler[Lambda: alert handler]
  handler --> sns[SNS]
  handler --> history[(DynamoDB: alert history)]
  web[Route 53, WAF, load balancer, Cognito] --> eks
  eks --> db[(PostgreSQL)]
  eks --> cache[(ElastiCache)]
  eks --> pos
  eks --> cmd[SQS: commands] --> sender[Lambda: command sender] --> iot
```

## How it is put together

| Decision | Why |
|---|---|
| One stream, four readers | The position writer, the trip analysis, the live map and the lake delivery each read at their own pace. One that stops or falls behind does not stop the others, and it can go back in the stream afterwards |
| Positions in DynamoDB, plans in PostgreSQL | Positions arrive all the time and are looked up by vehicle. Vehicles, drivers and jobs belong together and change rarely. A busy fleet does not slow down planning |
| A position is stored only if it is newer than the one there | A stream can deliver a record twice, and a vehicle sends old positions after it had no signal |
| Everything that happens goes over one event bus | The alerts do not have to know who found out. Another reader is one more rule |
| A queue in front of each function that acts, with a second one for what keeps failing | A message that cannot be handled is kept for a person to look at, and does not hold up the rest |
| Commands go through a queue, never straight to a vehicle | The vehicle may have no signal. A command has a time at which it expires, and counts as done when the vehicle has answered |
| Private ways to DynamoDB and Kinesis | The two busiest calls of the fleet services do not depend on the NAT gateways |

The notes on the services (`design_*`) say what has to be set and cannot be drawn: partition key, retention, retries,
expiry, who may use which topic.

**Network.** `10.70.0.0/16` in `eu-west-1`, with public (`10.70.0.0/24`, `10.70.1.0/24`), app (`10.70.32.0/20`,
`10.70.48.0/20`) and data (`10.70.20.0/24`, `10.70.21.0/24`) subnets in two zones. Each app subnet has the NAT gateway of its
own zone. The data subnets have no way out. The app subnets are large because every pod takes an address.

## What stops when one thing fails

This is what **See what breaks** answers, and `fleet_tracking_test.go` holds it to it.

| Lost | Stops | Keeps running |
|---|---|---|
| Fleet database | Planning | Positions, live map, opening the map, commands |
| Live map cache | The live map moving | Positions, opening the map, planning, commands |
| Position writer | Storing positions | Live map, opening the map (with the last stored positions), planning, commands |
| Alert handler | Nothing of the five paths Preflight can follow. Alerts wait in their queue | All five |
| Commands queue | Commands | Positions, live map, opening the map, planning |
| Telemetry stream | Positions and the live map | Opening the map, planning, commands |
| Fleet services | Live map, opening the map, planning, commands | Storing positions |
| One zone | Nothing, as far as Preflight can tell | Opening the map, planning, commands |

For the loss of a zone, Preflight does not know what happens to storing positions and to the live map: it has no record of how
IoT Core and the stream spread over zones, and says so.

## What Preflight cannot check here

11 of the 34 checked connections make sense, and their network could not be checked. No change to the design would alter that,
so the test shows them as **Not checked** and not as something to fix. They are the connections of the vehicles, Flink,
Firehose and Athena, those to Location, and the one from the load balancer to the sign-in. So three of the eight traffic paths have no answer
either: the area alert, the driving alert and the history.

The targets are 99.95 % available, back within 300 seconds, and at most 60 seconds of data lost. They are meant for losing an
instance or a zone. Restoring from a backup takes longer, and nothing here survives the loss of the Region. Whether the two
DynamoDB tables meet the last one is not assessed.

## Left out on purpose

Monitoring, audit logs, encryption keys, IAM roles and the image registry are not drawn. Every real system has them, and here
they would hide the flows. There is no request rate either: that depends on your fleet.

## What it rests on

Read in the AWS documentation on 2026-12-26:

| Fact | Page | Words |
|---|---|---|
| IoT Core writes messages into the stream | IoT Core, [`kinesis-rule-action`](https://docs.aws.amazon.com/iot/latest/developerguide/kinesis-rule-action.html) | "The Kinesis Data Streams (kinesis) action writes data from an MQTT message to Amazon Kinesis Data Streams." |
| It passes positions on to Location | IoT Core, [`location-rule-action`](https://docs.aws.amazon.com/iot/latest/developerguide/location-rule-action.html) | "The Location (location) action sends your geographical location data to Amazon Location Service." |
| What it cannot deliver goes somewhere else | IoT Core, [`rule-error-handling`](https://docs.aws.amazon.com/iot/latest/developerguide/rule-error-handling.html) | "If a problem occurs when activating an action, the rules engine activates an error action, if one is specified for the rule." |
| A vehicle without a signal keeps its messages | IoT Greengrass, [`greengrass-nucleus-component`](https://docs.aws.amazon.com/greengrass/v2/developerguide/greengrass-nucleus-component.html) | "The core device always spools QoS 1 messages unless the spool is full." |
| Readers with a read speed of their own do not slow each other | Kinesis, [`enhanced-consumers`](https://docs.aws.amazon.com/streams/latest/dev/enhanced-consumers.html) | "stream consumers that use enhanced fan-out don't have to contend with other consumers that are receiving data from the stream" |
| A reader can go back after a fault | Kinesis, [`kinesis-extended-retention`](https://docs.aws.amazon.com/streams/latest/dev/kinesis-extended-retention.html) | "A Kinesis data stream stores records from 24 hours by default, up to 8760 hours (365 days)." |
| A record can arrive twice | Lambda, [`with-kinesis`](https://docs.aws.amazon.com/lambda/latest/dg/with-kinesis.html) | "Lambda event source mappings process each event at least once, and duplicate processing of records can occur." |
| Location reports who enters or leaves an area | Location, [`location-events`](https://docs.aws.amazon.com/location/latest/developerguide/location-events.html) | "Only geofence events (ENTER and EXIT events, as devices enter or leave the geofenced areas) are sent to EventBridge by default." |
| Those events arrive on the default bus, and a rule there passes them on | EventBridge, [`eb-events`](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-events.html) | "When an AWS service in your account sends an event to EventBridge, it goes to your account’s default event bus." |
| Flink writes to DynamoDB | Managed Flink, [`how-sinks`](https://docs.aws.amazon.com/managed-flink/latest/java/how-sinks.html) | "you can use any Apache Flink sink connector to write into external systems, including AWS services, such as Kinesis Data Streams and DynamoDB" |
| The load balancer needs a way out to the sign-in | Load Balancing, [`listener-authenticate-users`](https://docs.aws.amazon.com/elasticloadbalancing/latest/application/listener-authenticate-users.html) | "ensure the security groups for your load balancer and the network ACLs for your VPC allow access to the endpoints" |
| The private way to DynamoDB adds its own route | PrivateLink, [`vpc-endpoints-ddb`](https://docs.aws.amazon.com/vpc/latest/privatelink/vpc-endpoints-ddb.html) | "When you associate a route table, we automatically add a route that points traffic destined for the service to the endpoint network interface." |
| The database is back within the 300 seconds | RDS, [`Concepts.MultiAZ.Failover`](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Concepts.MultiAZ.Failover.html) | "Failover times are typically 60–120 seconds." |
| Losing a zone loses no saved plan | RDS, [`Concepts.MultiAZSingleStandby`](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Concepts.MultiAZSingleStandby.html) | "In a Multi-AZ DB instance deployment, Amazon RDS automatically provisions and maintains a synchronous standby replica in a different Availability Zone." |
