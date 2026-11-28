resource "cloudipam_group" "network" {
  name         = "network-team"
  display_name = "Network team"
  members      = ["00000000-0000-0000-0000-000000000000"] # user ids
}
