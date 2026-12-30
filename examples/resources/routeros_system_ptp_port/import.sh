#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/system/ptp/port get [print show-ids]]
terraform import routeros_system_ptp_port.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_system_ptp_port.example "interface=ether4"
