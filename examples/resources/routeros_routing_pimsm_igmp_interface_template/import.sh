#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/routing/pimsm/igmp-interface-template get [print show-ids]]
terraform import routeros_routing_pimsm_igmp_interface_template.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_routing_pimsm_igmp_interface_template.example "instance=multicast-v6"
