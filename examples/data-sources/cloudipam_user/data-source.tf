data "cloudipam_user" "ada" {
  email = "ada@example.com"
}

resource "cloudipam_group" "network" {
  name    = "network"
  members = [data.cloudipam_user.ada.id]
}
