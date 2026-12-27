resource "cloudipam_group" "network" {
  name         = "network-team"
  display_name = "Network team"
  members      = [data.cloudipam_user.ada.id]

  # Members of this group of the identity provider join when they sign in.
  mappings = [{
    provider_id    = cloudipam_identity_provider.entra.id
    external_group = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
  }]
}
