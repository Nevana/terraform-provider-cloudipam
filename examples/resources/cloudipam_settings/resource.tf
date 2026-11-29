resource "cloudipam_settings" "this" {
  audit_retention_days = 365
  protect_new_blocks   = true
}
