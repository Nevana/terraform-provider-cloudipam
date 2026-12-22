# A block, a stage and a subnetwork; the subnet CIDR feeds an aws_subnet in the same plan.
terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
    aws       = { source = "hashicorp/aws" }
  }
}

provider "cloudipam" {} # CLOUDIPAM_URL and CLOUDIPAM_TOKEN

resource "cloudipam_org" "acme" {
  name        = "acme"
  hyperscaler = "aws"
}

resource "cloudipam_block" "main" {
  org_id = cloudipam_org.acme.id
  name   = "main"
  cidr   = "10.0.0.0/8"
}

resource "cloudipam_stage" "prod" {
  block_id      = cloudipam_block.main.id
  stage_type    = "prod"
  prefix_length = 16
}

resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  region        = "eu-central-1"
}

resource "aws_vpc" "main" { cidr_block = cloudipam_stage.prod.cidr }

resource "aws_subnet" "app" {
  vpc_id     = aws_vpc.main.id
  cidr_block = cloudipam_subnetwork.app.cidr
}
