#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/ip/firewall/raw get [print show-ids]]
terraform import routeros_ip_firewall_raw.rule "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_ip_firewall_raw.rule "comment=Drop DNS queries from the internet"
