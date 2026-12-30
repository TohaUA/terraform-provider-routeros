# The ID can be found via API or the terminal
# The command for the terminal is -> :put [/system/logging/action get [print show-ids]]

terraform import routeros_system_logging_action.syslog "*4"
#Or you can import a resource using one of its attributes
terraform import routeros_system_logging_action.syslog "name=syslog"
