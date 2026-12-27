# Signs in with the identity provider. The provider supplies the name at the first sign-in.
resource "cloudipam_user" "ada" {
  provider_id = cloudipam_identity_provider.entra.id
  email       = "ada@example.com"
}

# A local user gets a mail with a link to choose a password.
resource "cloudipam_user" "break_glass" {
  email          = "admin@example.com"
  display_name   = "Emergency access"
  is_super_admin = true
  invite         = true
}
