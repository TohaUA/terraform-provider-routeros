#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/interface/sstp-client get [print show-ids]]
terraform import routeros_interface_sstp_client.office "*F"
#Or you can import a resource using one of its attributes
terraform import routeros_interface_sstp_client.office "name=sstp-office"
