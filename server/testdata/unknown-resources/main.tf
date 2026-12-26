# A small design with parts Preflight has no Terraform mapping for: a streaming service, another cloud, and a module.
resource "aws_lb" "web" {
  load_balancer_type = "application"
}

resource "aws_db_instance" "orders" {
  engine = "postgres"
}

resource "aws_kinesis_stream" "clicks" {
  name = "clicks"
}

resource "aws_kinesis_stream" "audit" {
  name = "audit"
}

resource "google_compute_instance" "batch" {
  name = "batch"
}

# Read for what it says about the load balancer, so it is not one of them.
resource "aws_lb_target_group" "web" {
  port = 443
}

module "search" {
  source = "./search"
}
