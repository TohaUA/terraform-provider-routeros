#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/routing/pimsm/instance get [print show-ids]]
terraform import routeros_routing_pimsm_instance.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_routing_pimsm_instance.example "name=multicast-v6"
