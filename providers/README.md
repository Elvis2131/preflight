# Provider data

Everything Preflight knows about a cloud is data in this folder, not code.

| Where | What it says |
|---|---|
| `<cloud>/*.yaml` | How a Terraform resource maps onto the model: its type, its attributes, how it fails |
| `<cloud>/services/*.yaml` | What a service can connect to and how calls reach it, with a citation for every fact |
| `<cloud>/network/*.yaml` | The rules of the network itself: regions and zones, sizes of ranges, where each service stands, and the words behind every problem |
| `aws/candidates/*.yaml` | Ideas for service records, written by a program. Nothing reads them but people |

This page is about the second kind, and "The network itself" about the third. It is for the person writing a service record. The decisions behind it are
[ADR-009](../docs/adr/ADR-009-connection-policy-and-evidence.md) (what counts as evidence),
[ADR-010](../docs/adr/ADR-010-service-catalogue.md) (the catalogue) and
[ADR-012](../docs/adr/ADR-012-calls-to-provider-addresses.md) (services called at an address the cloud runs).

## The one rule

Write down only what you read on an official page today, in that page's words. If you cannot find it, leave it out.
A gap gives "could not check", which is honest. A guess gives a wrong answer that looks proven.

## How your facts become answers

A design draws an arrow from one service to another. The arrow shows where **data flows**. `core.CheckConnection`
reads both services' records and gives one answer:

| Answer | What has to be in the data |
|---|---|
| possible | A `connections` entry that fits, whose purpose the arrow states if it asks for that; or the sender runs customer code and the receiver `accepts` something |
| not supported (red) | A `not_supported` entry about what the arrow is for; or a `closed_lists` entry with `stated_by`, when the design states that purpose, the sender runs no customer code and the other end has been surveyed too |
| no documented way (amber) | Nothing fits, **and** the sender has an `outbound_survey`, **and** the receiver has an `inbound_survey` |
| could not check | Anything else |

So a half-written record is safe. It can only say "possible" about what you cited, and "could not check" about the
rest. Red and amber take deliberate extra work, because telling somebody that a real design is wrong is the worst
mistake this data can make.

## Adding a service, step by step

1. Check the service is in `services/_directory.yaml`. Add it if not. That alone gives it an identity and nothing more.
   If the pages say that it ends or takes no new customers, see "When a cloud ends a service".
2. Create `services/<service>.yaml`. Read the service's own guide: security, networking, logging, monitoring, events,
   backup, and its "integrations" or "working with other services" pages.
3. Write `runs_customer_code`, `settings`, `accepts` and `connections`. This is already useful. You can stop here.
4. Add `not_supported` and `closed_lists` only where a page says so in words.
5. Add the surveys last, once you have read every page listed under "Surveys" below.
6. Run the checks:

```sh
go test ./core ./providers/...          # the loader, and sweeps over every pair of services
go run ./cmd/check-service-quotes sqs.yaml   # fetches the pages this file cites and looks for every quote
go run ./cmd/check-service-quotes azure      # the same for one cloud; azure/dns.yaml is one file of it
go run ./cmd/check-service-quotes            # the same for every file, which is slow
```

Before writing a record, write down in `<cloud>/testdata/pairs/<you>.yaml` which connections AWS documents for the service, each
with its page, and which answers would be wrong. `TestCheckConnection_PairFiles` keeps them true. Write a row from the page,
never from what the evaluator said.

The loader reports every problem at once, with the file and the entry. It refuses unknown and misspelled keys.

## What counts as evidence

Every fact has `sources`. Each one has:

- `url`: a page on the cloud's own documentation site, over https, without a query string. Blogs, forums, re:Post,
  Terraform documentation and other people's diagrams do not count.
- `quote`: at least five words copied from that page as one unbroken run. No `...`, no tidying up. Paste it as it reads,
  including odd spacing around links and code.
- `checked`: the day **you** read it there, as `YYYY-MM-DD`. Do not copy the date from another entry.

A quote has to prove the fact, not just mention the topic:

- It names the other end. If it cannot (a heading above a bullet list, for example), say why it still covers it in
  `covers_ends_because`.
- "Service A **integrates with** service B" is not enough. Find the sentence that says what is sent, and which way.
- "such as", "for example", "includes" and the like mean the page has not listed everything. The loader then asks for
  `maybe_also`: what else could it be?
- `maybe_also` is also for ends that fit the words but may not really work. "Any web address" includes a static
  website, which cannot answer the call. Put your own code in `to` and the addresses in `maybe_also`.
- A page that does not mention something is **not** a no. A refusal needs a sentence with a refusal in it.

## Worked example

An invented cloud, so nothing here is a claim about a real one. This example is loaded by a test
(`TestReadmeExample`), which also fails if a field of the format is missing from it.

### `_directory.yaml`: every service a design can name

```yaml
# _directory.yaml
provider: example
provider_name: Example                 # what people call it, for sentences such as "Example uses 5000 for ..."
docs_host: docs.example.test            # the only site citations may come from
identities:
  - id: example_database                # the id designs use: a Terraform resource type or a palette id
    name: Example Database              # shown to users
  - id: example_database_serverless
    name: Example Database Serverless
  - id: example_function
    name: Example Function
  - id: example_store
    name: Example Store
    also_called: [object storage]       # other or older names: a quote may use them, and people may search for them
    searched_as: [bucket]               # words people search with that are not its names: no quote rests on them
  - id: example_metrics
    name: Example Metrics
  - id: example_directory
    name: Example Directory
  - id: example_server
    name: Example Server
    availability:                       # see "When a cloud ends a service"
      summary: Example ends this service in the autumn of 2027.       # only when none of the three below is exact
      note: One page says September 30, 2027, another says October 7, 2027.
      sources:
        - {url: https://docs.example.test/ending, quote: "Example Server September 30, 2027", checked: 2026-01-15}
        - {url: https://docs.example.test/server/ending, quote: "On October 7, 2027 we will end support for Example Server.", checked: 2026-01-15}
  - id: example_cluster
    name: Example Cluster
    availability:
      takes_no_new_customers: true
      sources:
        - {url: https://docs.example.test/cluster/overview, quote: Example Cluster is no longer open to new customers., checked: 2026-01-15}
  - id: example_firewall
    name: Example Firewall
    availability:
      ended_on: 2025-11-30              # it was over when you read the page
      note: Example Firewall Rules is another service and goes on.    # what the first sentence leaves out; optional
      sources:
        - {url: https://docs.example.test/ended, quote: "Example Firewall ended on November 30, 2025", checked: 2026-01-15}
  - id: example_worker
    name: Example Worker
    availability:
      ends_on: 2027-06-30               # it was still to come
      sources:
        - {url: https://docs.example.test/worker/ending, quote: "Example Worker will no longer be available after June 30, 2027.", checked: 2026-01-15}
  - id: example_role
    name: Example Role
    role: identity                      # something that holds permissions. A secret or a key store is a service, not this
    permissions: policy_documents       # they are in policy documents, which the permission checks read; leave it out if not
  - id: example_subnet
    name: Example Subnet
    role: network_part                  # network_part or identity: judged by the routing and permission checks instead
```

### `_groups.yaml`: services that several facts share

```yaml
# _groups.yaml
groups:
  - name: servers
    meaning: Things that run a database client the customer installs.
    members: [example_cluster, example_server]
```

A group is only shorthand. The loader replaces it with its members, so one wrong member is a wrong fact in every
entry that uses it. Make a group when a page treats the members alike, not because they feel similar.

### A full record

```yaml
# example_database.yaml
id: example_database

# Other identities that behave the same. states says which settings the identity itself settles.
also:
  - id: example_database_serverless
    states: {deployment: serverless}
    sources:
      - {url: https://docs.example.test/database/serverless, quote: Serverless is a deployment option of Example Database., checked: 2026-01-15}

# Can the customer run their own program inside it? If yes, it can call anything that accepts calls, and it never
# needs an outbound survey. Triggers and SQL extensions are not this: write those as connections.
# Write jobs instead of true if the code runs only in jobs or sessions that something has to start, such as a build.
# "Any program can read this queue" then no longer says that a message starts the job: a connection has to say so.
runs_customer_code:
  answer: false
  # conditions: []                      # required when the answer is true
  sources:
    - {url: https://docs.example.test/database/overview, quote: Example Database is a fully managed database service., checked: 2026-01-15}

# Design choices that change an answer below. Leave settings out if there are none.
settings:
  - key: deployment                     # one of the keys a design can state; see "Settings"
    label: deployment option            # shown to users: "the deployment option of Example Database"
    terraform_attribute: deployment_mode    # leave out if the resource type is the choice and also has the other one
    values:
      - {value: node_based, label: node-based, also: [provisioned]}   # also: other spellings designs use
      - {value: serverless, label: serverless}
    sources:
      - {url: https://docs.example.test/database/serverless, quote: You choose the deployment option when you create the database., checked: 2026-01-15}

# What it takes from any caller that is allowed in. This is what makes "a function calls it" possible. Traces read it
# too: a request over UDP is refused unless the list has udp, so a service that takes HTTP/3 needs both https and udp.
# If it takes that only when somebody turned it on, it goes in accepts_if_turned_on instead.
accepts:
  - traffic: tcp                        # http, https, tcp, udp, data_api or management_api
    when: any                           # required once the service has settings
    conditions:                         # what has to be set up; [] if nothing
      - The security group must let the caller in.
    default_port:                       # optional; offered as a suggestion, never assumed silently
      number: 5000
      sources:
        - {url: https://docs.example.test/database/connect, quote: The default port for the database is 5000., checked: 2026-01-15}
    except: [no_example_functions]      # refusals below that this general rule must not cover up
    sources:
      - {url: https://docs.example.test/database/connect, quote: Clients connect to the endpoint of the database over TCP., checked: 2026-01-15}
  - traffic: management_api             # creating, changing and deleting it; not application traffic
    when: any
    conditions: []
    sources:
      - {url: https://docs.example.test/database/api, quote: Use the API to create and delete databases., checked: 2026-01-15}

# What code cannot simply call, although it is allowed in. Only a sender that a connection names can use it.
accepts_from_named_callers:
  - traffic: udp
    because: The fast protocol needs a driver that has to be installed first.   # required here; shown to users
    when: any
    conditions: []
    sources:
      - {url: https://docs.example.test/database/fast, quote: The driver talks to the database over UDP., checked: 2026-01-15}

connections:
  # The other service does the work: it reads from the database. Data still flows out, so it is still "to".
  - mechanism: change_stream            # a short, stable name for this one feature
    summary: Example Metrics reads the database's change stream.   # shown to users
    to: [example_metrics]
    purpose: [event]                    # request, event, log_or_export, replication, administration
    when: {deployment: [node_based]}
    opened_by: target                   # who opens the network connection: source, target or service_side
    sent_by: service                    # customer_code: something you wrote makes the call, so its own way out decides. service: the cloud does
    conditions:
      - Turn on the change stream.
    sources:
      # unconfirmed: 2026-03-01           # next to checked: the words were gone that day. See "When a page changes"
      - {url: https://docs.example.test/database/streams, quote: Example Metrics polls the change stream for new records., checked: 2026-01-15}

  # Data flows in, so the other end is "from".
  - mechanism: bulk_load
    summary: The database loads files from a bucket.
    from: [example_store]
    purpose: [log_or_export]
    when: any
    opened_by: service_side             # the cloud moves it on its own network; your network rules play no part
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/database/load, quote: You can load data into a table from object storage., checked: 2026-01-15}

  # An arrow from a database to a file store means its data. These reports are about the database, so they only count
  # when the arrow says it is a log or export. Without that the answer stays as it was and says how to state it.
  - mechanism: usage_report
    summary: The database writes a daily report about its own use to a bucket.
    to: [example_store]
    only_when_stated: [log_or_export]   # instead of purpose, never next to it
    when: {deployment: [node_based]}
    opened_by: service_side
    sent_by: service
    conditions:
      - These are reports about the database itself, not its data. Turn them on.
    sources:
      - {url: https://docs.example.test/database/reports, quote: The database can write its usage report to object storage., checked: 2026-01-15}

  # The page leaves the list open, so this names what it says and admits the rest.
  - mechanism: sql_web_call
    summary: SQL in the database calls a web address.
    to: ["accepts:https"]               # any service that accepts this traffic
    maybe_also: ["accepts:http"]        # never "possible", but never warned about either
    covers_ends_because: The sentence is about any HTTPS address, whichever service answers there.
    except: [no_web_calls_to_store]     # refusals below that this general rule must not cover up
    purpose: [request]
    when: {deployment: [serverless]}
    opened_by: source
    sent_by: customer_code
    conditions: []
    example_port:                       # optional; the port in the page's own example, offered to a person who is asked for one
      number: 8000
      sources:
        - {url: https://docs.example.test/database/sql, quote: This example calls a web service on port 8000., checked: 2026-01-15}
    sources:
      - {url: https://docs.example.test/database/sql, quote: The function can call web services such as HTTPS endpoints., checked: 2026-01-15}

  - mechanism: client_tools
    summary: A database client on the server copies tables into the database.
    from: ["group:servers"]
    covers_ends_because: The page is about any machine the client is installed on.
    purpose: [replication]
    when: any
    opened_by: source
    sent_by: customer_code
    conditions: []
    conditions_for:                     # what only some of the other ends need, on top of conditions
      - ends: [example_cluster]         # as to, from or a group names them
        conditions:
          - Run the client in a container of the cluster.
    sources:
      - {url: https://docs.example.test/database/copy, quote: Install the client on a machine and run the copy command., checked: 2026-01-15}

  - mechanism: read_copy
    summary: A read copy follows the database.
    to:
      # This when is about the OTHER service's settings. same is asked for when both services have the same setting:
      # name it if the two values have to match, or write same: none.
      - {service: example_database, when: any, same: deployment}
    purpose: [replication]
    when: {deployment: [node_based]}
    opened_by: service_side
    sent_by: service
    conditions:
      - The copy must have the same deployment option.
    sources:
      - {url: https://docs.example.test/database/copies, quote: Example Database keeps the read copy up to date., checked: 2026-01-15}

  - mechanism: directory_sign_in
    summary: The database checks passwords with Example Directory.
    to: [example_directory]
    signs_in: true                      # an "authenticates via" arrow can mean this one
    purpose: [request]
    when: any
    opened_by: service_side
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/database/sign-in, quote: The database checks each password with Example Directory., checked: 2026-01-15}

# The page says no, in words, about these two services. One missing feature is not a refusal if another way exists.
not_supported:
  - mechanism: no_example_functions
    statement: Example Function cannot connect to Example Database.   # shown to users
    from: [example_function]
    purpose: [request, event, log_or_export]
    when: any
    fix: Run the code on a server instead.                            # shown to users
    sources:
      - {url: https://docs.example.test/database/limits, quote: Connections from Example Function are not supported., checked: 2026-01-15}

  - mechanism: no_web_calls_to_store
    statement: SQL in Example Database cannot call Example Store.
    to: [example_store]
    purpose: [request]
    # This refuses requests only. An arrow that does not say what it is for could mean something else, so it is not
    # refused, unless you can write down why it cannot.
    covers_unstated_because: Web calls are the only way a serverless database sends anything.
    when: {deployment: [serverless]}
    fix: Copy the data with a program on a server.
    sources:
      - {url: https://docs.example.test/database/sql, quote: Web calls to Example Store are not supported., checked: 2026-01-15}

# The page lists every other end a feature above can have, and says so.
closed_lists:
  - mechanisms: [change_stream]         # the connections it limits; both must name the same services
    summary: The change stream has a fixed set of readers.            # shown to users
    limits: [to]                        # to, from or both
    when: any
    count: 2                            # count the items on the page, then write them all
    items:
      - {text: Example Metrics dashboards, services: [example_metrics]}
      - {text: the desktop viewer, no_identity: true}                 # on the page, but not something a design can draw
    # Only with stated_by can the list refuse anything: a design that says "event" can only mean this mechanism.
    stated_by:
      purpose: [event]
      because: The change stream is the only way events leave the database.
    fix: Read the change stream with your own code and pass it on.
    sources:
      - {url: https://docs.example.test/database/streams, quote: The change stream can be read by the following., checked: 2026-01-15}

# "I looked everywhere, and this is all of it." Needed before anybody is warned.
outbound_survey:
  checked: 2026-01-15
  when: {deployment: [node_based]}      # the settings you looked at
  fix: Put a function or application between them that reads the database.   # optional; there is a default
  covers:                               # all six are required; replication is optional
    requests:
      found: [directory_sign_in, sql_web_call]   # every connection with "to" must be found somewhere
      sources:
        - {url: https://docs.example.test/database/sql, quote: This page lists the functions that make requests., checked: 2026-01-15}
    logs:
      found: []                         # nothing there: cite the page that would have said so
      sources:
        - {url: https://docs.example.test/database/logs, quote: Logs stay in the database and expire., checked: 2026-01-15}
    events:
      found: [change_stream]
      sources:
        - {url: https://docs.example.test/database/streams, quote: Database events are written to the change stream., checked: 2026-01-15}
    notifications:
      found: []
      sources:
        - {url: https://docs.example.test/database/alerts, quote: Alerts are shown in the console only., checked: 2026-01-15}
    backup_export:
      found: [usage_report]
      sources:
        - {url: https://docs.example.test/database/reports, quote: The report is the only file the database exports., checked: 2026-01-15}
    ml:
      found: []
      sources:
        - {url: https://docs.example.test/database/features, quote: This table lists every feature by version., checked: 2026-01-15}
    replication:
      found: [read_copy]
      sources:
        - {url: https://docs.example.test/database/copies, quote: Example Database keeps the read copy up to date., checked: 2026-01-15}
  exceptions:                           # settings you did not or could not survey; every value goes somewhere
    - when: {deployment: [serverless]}
      because: SQL in a serverless database can call any web address.   # shown to users
      when_unstated: warn               # warn: "no documented way, unless it is serverless". Or not_assessable
      sources:
        - {url: https://docs.example.test/database/sql, quote: The function can call web services such as HTTPS endpoints., checked: 2026-01-15}

# The same, for what it brings in by itself.
inbound_survey:
  checked: 2026-01-15
  when: any
  found: [bulk_load, client_tools]      # every connection with "from"
  sources:
    - {url: https://docs.example.test/database/load, quote: These are the ways to load data into the database., checked: 2026-01-15}
```

### A service that only has an API for administering it

```yaml
# example_firewall.yaml
id: example_firewall
runs_customer_code:
  answer: false
  sources:
    - {url: https://docs.example.test/firewall/overview, quote: The firewall inspects requests for your resources., checked: 2026-01-15}
administration_only: true               # required when accepts has no application traffic, so it is never an oversight
accepts:
  - traffic: management_api
    conditions: []
    sources:
      - {url: https://docs.example.test/firewall/api, quote: Use the API to create and change rules., checked: 2026-01-15}
```

### A service called at an address the cloud runs

```yaml
# example_worker.yaml
id: example_worker
runs_customer_code:
  answer: true
  conditions: []
  sources:
    - {url: https://docs.example.test/worker/overview, quote: Example Worker runs the program you upload., checked: 2026-01-15}
settings:
  - key: vpc_attached
    label: network setting
    terraform_attribute: network
    values:
      - {value: "true", label: in a network of yours}
      - {value: "false", label: outside your networks}
    sources:
      - {url: https://docs.example.test/worker/network, quote: You can attach a worker to a network of yours., checked: 2026-01-15}
accepts:
  - traffic: data_api
    when: any
    conditions: []
    sources:
      - {url: https://docs.example.test/worker/api, quote: Start a worker with a call to the API., checked: 2026-01-15}
# What it takes only after somebody turned it on, where no setting of a design says whether that is so. A request on that
# port gives "could not check" instead of a refusal. It never makes a connection possible.
accepts_if_turned_on:
  - traffic: udp
    port: 443
    when: any
    because: The worker takes HTTP/3 only when that is turned on, and the design does not say.   # shown to users
    sources:
      - {url: https://docs.example.test/worker/http, quote: Choose the HTTP versions that the worker answers., checked: 2026-01-15}
connections:
  - mechanism: store_reader
    summary: The worker service reads new files from a bucket and starts the worker with them.
    from: [example_store]
    purpose: [event]
    when: any
    opened_by: target
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/worker/store, quote: The service reads new files from Example Store and starts your worker., checked: 2026-01-15}
  - mechanism: name_answer
    summary: The worker service answers lookups of your name with the address of the server. The caller then connects there itself.
    only_a_lookup: true                 # it says where the name leads and sends nothing there, so no traffic is delivered
    to: [example_server]
    purpose: [request]
    when: any
    opened_by: service_side
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/worker/names, quote: A lookup of the name returns the address of an Example Server., checked: 2026-01-15}
```

### `_addresses.yaml`: how calls reach such a service

A call to these services leaves the design, so the question is whether the caller has a way out: from the cloud's own
network, over a route to a gateway, or through a private endpoint. Those ways are the same for every service, so they
are one file. A service that is called only through `data_api` has to be in `services` or in `not_reviewed`. An entry of
a table is not a sentence, so `name`, `other_names` and `public_address` are copied from the page as they stand there, and
`check-service-quotes` looks for them.

```yaml
# _addresses.yaml
port:                                   # the port of every address below
  number: 443
  sources:
    - {url: https://docs.example.test/network/addresses, quote: Every service address answers on port 443., checked: 2026-01-15}
public:                                 # the addresses are public
  - {url: https://docs.example.test/network/addresses, quote: Most services have a public address in each region., checked: 2026-01-15}
way_out:                                # so a caller in a network needs a route out
  - {url: https://docs.example.test/network/addresses, quote: Your network needs a gateway to reach a public address., checked: 2026-01-15}
route_endpoint:                         # a private endpoint that is a route in a route table
  - {url: https://docs.example.test/network/private, quote: A route endpoint adds a route to the service to your table., checked: 2026-01-15}
address_endpoint:                       # a private endpoint that is an address in a subnet
  - {url: https://docs.example.test/network/private, quote: An address endpoint has an address in each of your subnets., checked: 2026-01-15}
own_name:                               # which calls an address endpoint takes
  - {url: https://docs.example.test/network/private, quote: With private names on the usual name leads to the endpoint., checked: 2026-01-15}
name_lookup:                            # what a network needs before names in it lead to a private endpoint
  - {url: https://docs.example.test/network/private, quote: Turn on host names in your network to use private names., checked: 2026-01-15}
one_per_table:                          # a route table takes one route endpoint for a service
  - {url: https://docs.example.test/network/private, quote: A route table takes one endpoint for each service., checked: 2026-01-15}
one_per_zone:                           # an address endpoint takes one subnet in a zone
  - {url: https://docs.example.test/network/private, quote: Choose one subnet in each zone., checked: 2026-01-15}
policy:                                 # what an endpoint without a policy of its own lets through
  - {url: https://docs.example.test/network/private, quote: An endpoint without a policy gives full access., checked: 2026-01-15}
endpoint_words:                         # what people read when they add a private endpoint; no answer rests on it but the name
  called: private endpoint              # what the cloud calls it, for sentences such as "through the private endpoint"
  route:                                # leave a kind out if the cloud does not have it
    called: route endpoint
    says: It is a route in a route table. Example does not charge for it.
    but: Calls from outside the network cannot use it.          # what it cannot do; optional
    sources:
      - {url: https://docs.example.test/network/private, quote: There is no charge for a route endpoint., checked: 2026-01-15}
  address:
    called: address endpoint
    says: It is an address in one subnet per zone. Example charges for every hour.
    sources:
      - {url: https://docs.example.test/network/private, quote: You pay for every hour of an address endpoint., checked: 2026-01-15}
endpoint_names:                         # the page that lists every endpoint name, and what stands before a name there
  url: https://docs.example.test/network/private-names
  prefix: test.example.
  checked: 2026-01-15
services:
  - id: example_worker
    names:
      - name: worker                    # as endpoint_names lists it, without the prefix
        public_address: worker.example.test     # as page lists it
        page: https://docs.example.test/network/addresses
        endpoints: [route, address]     # the kinds of private endpoint this name has; leave out if none
        own_name_only:                  # an address endpoint never takes calls to the usual name; leave out if it can
          - {url: https://docs.example.test/worker/private, quote: Private names are not available for Example Worker., checked: 2026-01-15}
        checked: 2026-01-15
      - name: worker-files
        public_address: files.worker.example.test
        page: https://docs.example.test/network/addresses
        endpoints: [address]
        endpoint_page: https://docs.example.test/worker/private     # lists the endpoint name; leave out if endpoint_names does
        only_for: [store_reader]        # mechanisms of this service whose calls go here, and no others
        not_enough:                     # what else a call needs; shown to users after "is not enough by itself:"
          because: the list of files comes from Example Worker, which needs a way of its own
          service: example_worker       # the service that names, when it is in services: Preflight then checks the way there too
          endpoint: route               # and the kind of endpoint the page asks for there. Leave both out if nobody knows
          sources:
            - {url: https://docs.example.test/worker/private, quote: Files also need a route endpoint for the worker., checked: 2026-01-15}
        checked: 2026-01-15
    other_names: [worker-admin]         # names of parts nobody worked out: an endpoint for one gives "could not check"
    other_names_on:                     # more of them, on pages other than endpoint_names
      - {page: https://docs.example.test/worker/private, names: [worker-secure], checked: 2026-01-15}
not_reviewed: []                        # {id: ..., because: ...} for a service whose address was not worked out
calls_from:                             # where customer code runs, when a setting decides it and not the drawing
  - id: example_worker
    when: {vpc_attached: ["false"]}
    place: provider_network             # which has internet access; or own_subnets
    sources:
      - {url: https://docs.example.test/worker/network, quote: Without a network the worker runs in ours with internet access., checked: 2026-01-15}
  - id: example_worker
    when: {vpc_attached: ["true"]}
    place: own_subnets
    no_public_address: true             # so an internet gateway does not serve it
    sources:
      - {url: https://docs.example.test/worker/network, quote: A worker in your network never gets a public address., checked: 2026-01-15}
made_by_provider:                       # connections (sent_by: service) the cloud makes from a network of its own
  - id: example_worker
    mechanisms: [store_reader]
    sources:
      - {url: https://docs.example.test/worker/store, quote: The reader runs in a network that we manage., checked: 2026-01-15}
outside_network:                        # services the cloud runs outside your network, whatever their settings
  - services: [example_store]
    sources:
      - {url: https://docs.example.test/store/network, quote: Example Store is not part of any network of yours., checked: 2026-01-15}
```

`outside_network` is for the drawing: a service in it that is dropped on a subnet comes to lie beside the network, with
the reason. No answer about a design rests on it. A service that is in subnets with one setting and not with another
does not belong here, and about a service that is not here nothing is claimed: it can be placed in a subnet.

## The network itself

`<cloud>/network/` holds what `core/design_problems.go` needs to find what is wrong with a network and to offer a repair.
The rules are in core and name no cloud. The numbers, the names and the words are here.

| File | What it says |
|---|---|
| `regions.yaml` | Every region with its zones. `zones_note` is shown to people and says what the page leaves open: AWS gives letters to each account by itself |
| `parts.yaml` | Which services are the VPC, the subnet, the route table and so on, the sizes a range can have, how many addresses the cloud keeps, the ranges it takes no network in (`refused`), and those that are only offered when nothing else is free (`avoided`) |
| `places.yaml` | Which subnets a service is put into when it is dropped, in how many zones it has to be, and whether it can be outside a subnet. The first entry that fits counts |
| `one_network.yaml` | Which services have all their subnets in one VPC. What may stand in several, and what the pages say nothing about, is not in it |
| `rules.yaml` | One quote for every kind of problem. The keys are core's, and the loader refuses a missing or an unknown one |

`tier` and `everywhere` in `places.yaml` are advice of ours about where people put such things. Whatever a problem rests
on (`zones`, `needed`) has a source. A quote that is marked `unconfirmed` takes its fact out: a problem without a
confirmed page is advice and never "has to be fixed", and a repair that rested on it is not offered.

## When a page changes

Every Monday a job (`.github/workflows/service-quotes.yml`) opens every cited page and looks for the quotes and the
complete lists. If one has gone, it opens a pull request that adds one line to that entry:

```yaml
      - url: https://docs.example.test/database/streams
        quote: Example Metrics polls the change stream for new records.
        unconfirmed: 2026-03-01
        checked: 2026-01-15
```

From then on whatever rested on that entry gives "could not check", and nothing else changes. A list that no longer
matches the page gets the line above its `count`, and an item that is no longer on it gets one of its own. A page that
could not be fetched changes nothing.

In `_addresses.yaml` the line goes into the entry that uses the word from the table: the name, `endpoint_names`, or the
service itself when it is one of its `other_names`. A call to a name with the line cannot be checked, and neither can one
from a place whose words have gone. A line in what every address shares (`port`, `public`, the two kinds of endpoint and
so on) takes all of them. Whether two services connect rests on none of this and stays.

A person then reads the page and settles it, in the same pull request if you like:

- The page says the same in other words: copy the new quote, set `checked` to today, and remove `unconfirmed`.
- A list has new items or lost some: change `items`, `count` and the connection to match, and do the same.
- The page no longer says it anywhere: remove the entry. Read the survey again first, because without the entry the
  survey claims that there is no way.

Never remove the line without reading the page. To see what the job would do, run
`go run ./cmd/check-service-quotes -downgrade` and look at `git diff`.

## When a cloud ends a service

The service stays in `_directory.yaml`, so that old designs open, and its record stays too. Say what the cloud says in
`availability`. People see it in the library, on a service they have drawn and in its settings. It changes no answer.

- `ended_on` for a day that was over when you read the page, `ends_on` for one still to come. The loader compares the
  day with `checked`, and the sentence it makes stays true whatever the day is. When you read the page again after the
  end, change `ends_on` to `ended_on`.
- `takes_no_new_customers` when that is all. Existing customers go on, so the service has not ended.
- `summary` when none of these is exact: only a part ended, or two pages give different days. Say so in `note`, and do
  not choose one of the days yourself.
- A quote has to name the service, and give the day with it: many services end on the same day. Any other day in the
  words has to be in a quote too.
- AWS lists what has ended, is ending and is closed to new customers in its General Reference. The service's own guide
  says it more exactly, but goes away some time after the end. So cite the General Reference first for `ended_on`.
- If only a feature ends, write it as a condition of the connections that need it, not here.

A service with a new name keeps its `id`. Put the old name in `also_called`: people find it under both.

## Where to look for what is missing

`go run ./cmd/runnerd -fetch-candidates` reads three public AWS repositories and rewrites `aws/candidates/`. It lists
connections that AWS's own tools mention and these records do not, and services that are not in the directory. That is
a reading list, not knowledge: a candidate changes no answer. To use one, read the documentation page and write the
record as described above ([ADR-011](../docs/adr/ADR-011-knowledge-upkeep.md)).

## Choosing the right words

**Which file does a connection go in?** The file of the service that does the work, and only there. Lambda polls SQS,
so that is in `lambda.yaml` as `from: [aws_sqs_queue]`, not in `sqs.yaml`. The same mechanism written in two files is
refused.

**`to` or `from`?** Follow the data, not the call. A service that fetches rows from yours receives data, so in your
file it is `to`, opened by the target.

**The service that does the work has no file yet?** Write its file, even if that one connection is all it says. A
record without surveys never warns or refuses anything by leaving something out.

**`opened_by`.** `source` is the end the data leaves, `target` the end it arrives at. Use `service_side` only when the
cloud moves the data on its own network and the design's subnets, routes and security groups play no part. If the page
tells you to open a security group, it is not `service_side`.

**`sent_by`.** `customer_code` if somebody has to write something that makes the call: a function, SQL, a script.
`service` if it happens once a setting is on.

**`purpose`.** Give every purpose a user could reasonably choose for this feature. Work about the service itself
(logs, metrics, audit, exports, backups) is `log_or_export`. Somebody calling and waiting is `request`. Something
announced when it happens is `event`. A second copy kept up to date is `replication`. Changing or operating the other
service is `administration`.

**`only_when_stated`.** Write it instead of `purpose` when the feature is real but is not what an arrow without a
purpose most likely means. The usual case is a service telling EventBridge about itself: an arrow from a database to a
queue means rows, and an event about a failover is not a row. Such a way

- counts only when the arrow states one of its purposes, and then the answer is possible with its conditions;
- never changes the answer to an arrow without a purpose. A warning or a refusal stays, and the answer says that the way
  exists and which purpose to choose;
- still belongs in the survey, under `found`.

Its first condition says what is really sent: "These are events about the database itself, not changes to your data."

**`conditions` and `conditions_for`.** `conditions` holds what has to be set up for every other end, and is shown with
each of them. When a feature covers several services and one needs something of its own, that goes in `conditions_for`,
with the ends it is for: nobody who connects a queue wants to read about the stream of a table. A condition in
`conditions` that names one of several ends is refused.

**A service id, `group:`, `accepts:` or `runs:customer_code`?** A service id when the page names it: a fact that names
the other end beats a general one for the same purpose. `group:NAME` when the page treats the members alike.
`accepts:https` (or http, tcp, udp, data_api) when the page says any address of that kind works. `runs:customer_code`
when the page says your own code does it, wherever the code runs. That one is only for `to`, meaning data the code
fetches, such as reading messages. Code calling *into* a service is already covered by `accepts`.

**Records of administration calls.** Many services tell EventBridge only that somebody called their API, through
CloudTrail. If the service holds no data, such as a firewall, record the rule that passes these on with
`only_when_stated: [event]`. If it holds data, record the event bus only: people read an "events" arrow from a store as
"when my data changes", and these records are not that.

**`accepts` means any code that is let in.** A function, a container and a build job all count as callers. If a caller
needs more than a network path, such as a file system that has to be mounted, record it in
`accepts_from_named_callers` with the reason, and name the callers the pages name in `connections`. Any other service that runs code then gives "could not check".

**An address inside a network.** If the pages say a service can only be reached from inside a VPC, a caller that says it
is outside one is a refusal: `from: [{service: aws_lambda_function, when: {vpc_attached: ["false"]}}]`, with
`except` on the `accepts` entry. Give the refusal a name no other file uses, and write one refusal for each direction:
`except` finds it by name, and has to notice when it is gone. If the service can also have a public address, it is a condition, not a refusal.

**Settings.** The keys a design can state are `client_authentication` (`iam`, `scram`, `tls`, `plaintext`),
`deployment` (`node_based`, `serverless`), `engine`, `load_balancer_type` and `vpc_attached` (`"true"`, `"false"`, with
the quotes). Once a service has settings, every
fact about it, in every file, must say `when`. If you add settings to a service that other files already name, those
files stop loading until each one says which settings it is about. That is on purpose. A value nobody listed gives
"could not check".
A design states a setting through the service's own mapping file: `service_settings` in `<cloud>/<resource>.yaml`,
with the same key and the same Terraform attribute. A test fails if your record needs a setting the mapping never
reads. A setting a design declares but Preflight cannot read (a variable, for example) counts as left open.

**`same`.** When a connection joins two services that have the same setting (often a service and itself), say whether
the values must match: `same: engine` for a copy that needs the same engine at both ends, `same: none` for a query
across two databases. If they must match, a condition has to say so in words.

**One feature or all of them?** A `not_supported` entry refuses its `purpose` and nothing else. "A cannot send events
to B" does not refuse an arrow that may stand for a log export. It also may not contradict a connection recorded
between the same two services: the loader compares them.

**`when_unstated`.** What to say when the design leaves the setting open. `warn` keeps the amber answer and names the
exception; use it when the excepted choices are the unusual ones. `not_assessable` asks the user to choose first.

**Resources that join two services.** Some Terraform resources are a connection: an event source mapping, a topic
subscription, a pipe. Their file in `<cloud>/<resource>.yaml` has `states_connections` and nothing else. It says which
attribute names each end, which way the data goes, and what for:

```yaml
resource_type: example_subscription
states_connections:
  - from: {attribute: topic}
    to:
      attribute: endpoint
      through: {example_function_alias: function} # an alias only stands for its function
    purpose: event
    only_when: {attribute: protocol, values: [function, queue]}
    citation: "the page that says what the attributes hold, its words, and the day you read it"
```

It does not say whether the connection works: your service record does. An end nobody can read gives "could not
check". `block.attribute` reads a nested block, and each block is a connection of its own.

## Closed lists

A list is closed only when the page says it is complete: "the following are supported", "one of these destinations",
or a table that is the definition of the feature. "Works with services such as", an integrations page, or a list of
examples is not closed.

Leave `stated_by` out unless a design that states the purpose cannot mean anything else. The loader refuses it if
another connection in the same file has that purpose and reaches something that is not on the list. Without `stated_by`
the list refuses nothing. Either way `check-service-quotes` compares it with the page. If it says `LIST CHANGED`, the
list has to be marked until somebody has read the page again: see "When a page changes".

Each source's quote must be the words directly above the list or table on the page. If the page splits the list over
several tables, cite the words above each one, in order, and write all the items as one list. A feature that works in
more than one way (a push to a web address, a delivery inside the cloud) is several connections: name them all in
`mechanisms`.

If "any web address" is on the list, write `accepts:https`. Such a list refuses only services that take no
application traffic at all, because any other might answer at a web address.

## Surveys

An outbound survey says "I looked for every way this service sends data". Read at least: the feature list, the
"working with other services" pages, logging, monitoring, events, notifications, backup, export, machine learning,
and, for a database, every engine's extensions. Then:

- List under `found` every connection you recorded. The loader refuses a survey that misses one.
- For a kind with nothing in it, cite the page that would have listed it.
- If a page is open-ended for some setting, make that an exception. Do not survey what you did not read.
- Include what is easy to forget because nobody thinks of it as traffic: encryption keys, certificates, stored
  credentials, and the directory it checks passwords with. People draw those arrows too.
- Include what AWS joins with settings alone: an EventBridge pipe or rule, or a CloudWatch alarm. If the page shows it
  between these two services, it is possible, and the condition says what to create. If it takes code of your own in
  between, it is not.
- Read the pages of every engine and edition the service has. What one engine can do is not listed under another.
- If the service can call any address (webhooks, HTTP targets, custom scripts), do **not** write a survey. Nothing can
  be ruled out.

An inbound survey is about data the service brings in to do its job, not files an administrator points it at while
setting it up. Without one, nobody is ever warned about an arrow into this service.

## What the checks cannot catch

Ask somebody else to read your record against the pages, looking for these:

- a quote that is on the page but is about a different feature, edition or direction
- a condition that was left out ("only in the same Region", "standard queues only")
- a survey that skipped a page, or a feature that only one engine has: this is what puts a false warning on a real
  design
- a list treated as closed that only looks complete
- a refusal that is true for one feature while another feature does the job
- a group with a member the page does not mean
- in `_addresses.yaml`, a missing `own_name_only`, `not_enough` or `other_names`: the answer is then more certain than the
  pages are

Being listed is not being reviewed, and being reviewed is not being simulated: a record here says two services can be
connected. It does not say Preflight can predict what happens when one of them fails.
