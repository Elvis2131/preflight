# orders-api-pool-oversized

The orders service with a connection pool in front of AWS, and **a deliberately oversized pool**
(`POOL_MAX = 500`): under concurrency it opens as many connections as there are requests in flight.
`samples/orders-api-pool-sized` is the control with `POOL_MAX = 8`; nothing else differs. They exist
to test the local load test (PC-175): against a database that allows 20 connections, this one can
outgrow the limit and the control cannot.
