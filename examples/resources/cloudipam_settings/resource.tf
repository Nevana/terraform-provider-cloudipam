resource "cloudipam_settings" "this" {
  audit_retention_days = 365
  protect_new_blocks   = true

  # These need cloudipam 0.1.0-alpha.6 or newer.
  reuse_delay_days        = 30
  secondary_range_overlap = "reject"
  accepted_overlap_ranges = ["172.31.0.0/16"]
}
