# Every kind of resource that joins two services, with connections AWS documents, one it does not support (a Network
# Load Balancer has no Lambda targets) and one nobody has found documented (a database as an event source).
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_lb" "web" {
  name               = "web"
  load_balancer_type = "application"
}
resource "aws_lb" "network" {
  name               = "network"
  load_balancer_type = "network"
}
resource "aws_lb_target_group" "web" { target_type = "lambda" }
resource "aws_lb_listener" "web" {
  load_balancer_arn = aws_lb.web.arn
  port              = 443
  protocol          = "HTTPS"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.web.arn
  }
}
resource "aws_lb_target_group_attachment" "web" {
  target_group_arn = aws_lb_target_group.web.arn
  target_id        = aws_lambda_function.worker.arn
}
resource "aws_lb_target_group" "network" { target_type = "lambda" }
resource "aws_lb_listener" "network" {
  load_balancer_arn = aws_lb.network.arn
  port              = 443
  protocol          = "TCP"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.network.arn
  }
}
resource "aws_lb_target_group_attachment" "network" {
  target_group_arn = aws_lb_target_group.network.arn
  target_id        = aws_lambda_function.worker.arn
}
resource "aws_lambda_function" "worker" { function_name = "worker" }
resource "aws_lambda_alias" "live" {
  name             = "live"
  function_name    = aws_lambda_function.worker.function_name
  function_version = "1"
}
resource "aws_sqs_queue" "jobs" { name = "jobs" }
resource "aws_sqs_queue" "failed" { name = "failed" }
resource "aws_sns_topic" "news" { name = "news" }
resource "aws_dynamodb_table" "orders" { name = "orders" }
resource "aws_s3_bucket" "files" { bucket = "files" }
resource "aws_db_instance" "customers" {
  engine   = "mysql"
  multi_az = true
}
resource "aws_lambda_event_source_mapping" "queue" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_alias.live.arn
}
resource "aws_lambda_event_source_mapping" "table" {
  event_source_arn = aws_dynamodb_table.orders.stream_arn
  function_name    = aws_lambda_function.worker.arn
}
resource "aws_lambda_event_source_mapping" "database" {
  event_source_arn = aws_db_instance.customers.arn
  function_name    = aws_lambda_function.worker.arn
}
resource "aws_sns_topic_subscription" "jobs" {
  topic_arn = aws_sns_topic.news.arn
  protocol  = "sqs"
  endpoint  = aws_sqs_queue.jobs.arn
}
resource "aws_s3_bucket_notification" "files" {
  bucket      = aws_s3_bucket.files.id
  eventbridge = true
  lambda_function {
    lambda_function_arn = aws_lambda_function.worker.arn
    events              = ["s3:ObjectCreated:*"]
  }
  queue {
    queue_arn = aws_sqs_queue.jobs.arn
    events    = ["s3:ObjectRemoved:*"]
  }
}
resource "aws_cloudwatch_event_target" "nightly" {
  rule = "nightly"
  arn  = aws_lambda_function.worker.arn
}
resource "aws_pipes_pipe" "retry" {
  name     = "retry"
  role_arn = "arn:aws:iam::111122223333:role/pipe"
  source   = aws_sqs_queue.failed.arn
  target   = aws_sqs_queue.jobs.arn
}
