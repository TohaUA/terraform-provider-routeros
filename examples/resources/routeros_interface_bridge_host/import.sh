#The ID can be found via API or the terminal
#The command for the terminal is -> /interface/bridge/host/print show-ids where !dynamic
terraform import routeros_interface_bridge_host.printer "*1A"
#Or you can import a resource using one of its attributes
terraform import routeros_interface_bridge_host.printer "comment=Printer"
