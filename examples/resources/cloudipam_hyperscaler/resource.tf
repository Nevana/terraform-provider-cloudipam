resource "cloudipam_hyperscaler" "onprem" {
  slug                    = "onprem"
  display_name            = "On premises"
  reserved_ips_per_subnet = 2
}

resource "cloudipam_org" "dc" {
  name        = "dc"
  hyperscaler = cloudipam_hyperscaler.onprem.slug
}
