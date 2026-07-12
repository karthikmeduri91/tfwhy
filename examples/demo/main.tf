// Demo project for trying tfwhy without any cloud credentials.
// Uses only the hashicorp/local and hashicorp/random providers.

terraform {
  required_providers {
    local = {
      source = "hashicorp/local"
    }
    random = {
      source = "hashicorp/random"
    }
  }
}

variable "app_config" {
  description = "Contents of the generated app config file"
  type        = string
  default     = "listen_port = 8080"
}

resource "random_pet" "database_name" {
  # Changing the length forces a full replacement of the pet name,
  # which cascades into the "database" config file below.
  length = 2
}

resource "local_file" "prod_database_config" {
  filename = "${path.module}/out/prod-database.conf"
  content  = "db_name = ${random_pet.database_name.id}\n"
}

resource "local_file" "app_config" {
  filename = "${path.module}/out/app.conf"
  content  = "${var.app_config}\n"
}

output "database_name" {
  value = random_pet.database_name.id
}
