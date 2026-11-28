data "cloudipam_block" "main" {
  org_id = data.cloudipam_org.acme.id
  name   = "main"
}
