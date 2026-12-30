#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/routing/pimsm/static-rp get [print show-ids]]
terraform import routeros_routing_pimsm_static_rp.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_routing_pimsm_static_rp.example "instance=multicast-v6"
