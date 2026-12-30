#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/interface/pppoe-server/server get [print show-ids]]
terraform import routeros_interface_pppoe_server_service.isp "*3"
#Or you can import a resource using one of its attributes, if only one server has this value
terraform import routeros_interface_pppoe_server_service.isp "interface=ether2"
