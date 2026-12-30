#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/ip/cloud/back-to-home-user get [print show-ids]]
terraform import routeros_ip_cloud_back_to_home_user.example "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_ip_cloud_back_to_home_user.example "name=mobile-user"
