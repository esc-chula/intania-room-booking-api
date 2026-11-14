variable "project_id" {
  type = string
}

variable "region" {
  type    = string
  default = "asia-southeast1"
}

variable "spreadsheet_id" {
  type = string
}

variable "sheet_range" {
  type = string
}

variable "log_level" {
  type    = string
  default = "info"
}

variable "shutdown_timeout" {
  type    = string
  default = "10s"
}

variable "db_connect_timeout" {
  type    = string
  default = "5s"
}

variable "google_allowed_domain" {
  type    = string
  default = "student.chula.ac.th"
}

variable "google_allowed_suffix" {
  type    = string
  default = "21"
}

variable "image_url" {
  description = "Artifact Registry image URL; leave empty for the initial registry and identity bootstrap."
  type        = string
  default     = ""
}

variable "db_runtime_enabled" {
  type    = bool
  default = false
}
variable "google_client_id" {
  type    = string
  default = ""
}
variable "google_redirect_url" {
  type    = string
  default = ""
}
variable "frontend_url" {
  type    = string
  default = ""
}
variable "secret_versions" {
  type = map(string)
  default = {
    database-url         = "1"
    jwt-secret           = "1"
    google-client-secret = "1"
  }
}
