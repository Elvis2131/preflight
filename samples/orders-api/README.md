# orders-api

A deliberately small app for trying Preflight's local environment and journeys. Python standard
library only. It exposes `POST /orders`, `GET /orders/<id>` and `GET /health` on port 8080, stores an
order in a DynamoDB table and puts a message on an SQS queue.

The design it goes with is the `local-orders-api` template (golden/templates): load it, link this
folder to the API box (Link local folder, the absolute path of this directory), build locally, then
run the `checkout` journey under "Journeys on your machine". The code deliberately contains nothing the code
analysis is looking for except that it has no circuit breaker.
