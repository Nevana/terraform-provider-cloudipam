data "cloudipam_orgs" "aws" {
  hyperscaler = "aws"
}

output "aws_orgs" {
  value = data.cloudipam_orgs.aws.orgs[*].name
}
