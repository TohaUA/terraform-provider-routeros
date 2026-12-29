#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/tool/romon/port get [print show-ids]]
terraform import routeros_tool_romon_port.lan "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_tool_romon_port.lan "interface=ether2"
#The built-in entry
terraform import routeros_tool_romon_port.all "interface=all"
