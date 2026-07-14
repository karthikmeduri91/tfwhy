// LocalStack test project for tfwhy: real AWS resource types with no
// AWS account. Start LocalStack first:
//   docker run -d --name localstack -p 4566:4566 localstack/localstack

terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true

  endpoints {
    s3  = "http://localhost:4566"
    iam = "http://localhost:4566"
    ec2 = "http://localhost:4566"
    sqs = "http://localhost:4566"
  }
}

resource "aws_s3_bucket" "prod_data" {
  bucket = "tfwhy-prod-data"
  tags = {
    env = "prod"
  }
}

resource "aws_sqs_queue" "jobs" {
  name                      = "tfwhy-jobs"
  message_retention_seconds = 3600
}

resource "aws_security_group" "web" {
  name        = "tfwhy-web"
  description = "web ingress"

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_iam_user" "ci" {
  name = "tfwhy-ci"
}
