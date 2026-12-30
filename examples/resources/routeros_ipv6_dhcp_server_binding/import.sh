#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/ipv6/dhcp-server/binding get [print show-ids]]
terraform import routeros_ipv6_dhcp_server_binding.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_ipv6_dhcp_server_binding.example "address=2001:db8::10/128"
