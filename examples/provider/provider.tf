terraform {
  required_providers {
    phron = {
      source = "registry.opentofu.org/phron-net/phron"
    }
  }
}

# Credentials come from PHRON_CLIENT_ID and PHRON_CLIENT_SECRET
# (both shown on the console's API clients page).
provider "phron" {}
