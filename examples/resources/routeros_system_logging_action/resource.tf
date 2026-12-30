resource "routeros_system_logging_action" "syslog" {
  name               = "syslog"
  target             = "remote"
  remote             = "192.168.1.1"
  remote_log_format  = "syslog" # The syslog_* arguments apply to this format.
  syslog_facility    = "user"
  syslog_severity    = "notice"
  syslog_time_format = "iso8601"
}
