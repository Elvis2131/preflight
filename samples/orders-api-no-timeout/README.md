# orders-api-no-timeout

`samples/orders-api` with one deliberate defect: its calls to AWS have no timeout. A latency fault
on the local AWS makes its requests hang for as long as the delay, which is what the local fault
test (PC-174) looks for. `samples/orders-api` is the control: it gives up after 5 seconds.
