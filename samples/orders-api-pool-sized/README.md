# orders-api-pool-sized

The CONTROL: the orders service with a correctly sized connection pool
(`POOL_MAX = 8`): under any concurrency it opens at most 8 connections.
`samples/orders-api-pool-sized` is the control with `POOL_MAX = 8`; nothing else differs. They exist
to test the local load test (PC-175): against a database that allows 20 connections, this one can
outgrow the limit and the control cannot.
