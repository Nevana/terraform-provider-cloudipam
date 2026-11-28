# The allocated range feeds the cloud subnet in the same plan.
resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  region        = "eu-central-1"
}

resource "aws_subnet" "app" {
  vpc_id     = aws_vpc.main.id
  cidr_block = cloudipam_subnetwork.app.cidr
}
