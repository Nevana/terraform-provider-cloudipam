resource "cloudipam_org" "acme" {
  name             = "acme"
  hyperscaler      = "aws"
  recursive_delete = false # the default: destroy fails while the org still has blocks
}

resource "cloudipam_block" "main" {
  org_id              = cloudipam_org.acme.id
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = true # destroy is refused until this is false and applied
}
