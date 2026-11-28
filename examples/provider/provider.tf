provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUD_IPAM_URL
  token = var.ipam_token             # or CLOUD_IPAM_TOKEN, an ipam_t_… API token
}
