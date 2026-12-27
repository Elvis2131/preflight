# orders-api

A deliberately small app for trying Preflight's local environment and journeys. Python standard
library only. It exposes `POST /orders`, `GET /orders/<id>` and `GET /health` on port 8080, stores an
order in a DynamoDB table and puts a message on an SQS queue.

The design it goes with is the `local-orders-api` template (golden/templates): load it, press **Use the
sample code** (or link this folder to the API box by hand), build locally, then test the path
`Checkout`. The order to send is filled in; it comes from [preflight.json](preflight.json).

The code deliberately contains nothing the code analysis is looking for except that it has no circuit
breaker.
