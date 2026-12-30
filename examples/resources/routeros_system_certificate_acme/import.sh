#The ID can be found via API or the terminal
#The command for the terminal is -> :put [/certificate get [print show-ids]]
terraform import routeros_system_certificate_acme.public "*1"
#Or you can import a resource using one of its attributes
terraform import routeros_system_certificate_acme.public "name=public-name"
