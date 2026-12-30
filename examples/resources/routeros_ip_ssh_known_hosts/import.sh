#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/ip/ssh/known-hosts get [print show-ids]]
terraform import routeros_ip_ssh_known_hosts.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_ip_ssh_known_hosts.example "host=192.0.2.10"
