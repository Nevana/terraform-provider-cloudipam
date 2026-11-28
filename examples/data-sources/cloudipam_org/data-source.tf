# Find an org managed elsewhere by its name.
data "cloudipam_org" "acme" {
  name = "acme"
}
