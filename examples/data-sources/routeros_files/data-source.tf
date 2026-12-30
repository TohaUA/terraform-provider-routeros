# Filter by name: without a filter the data source reads every file on the
# router, including the contents of each one.
data "routeros_files" "files" {
  filter = {
    name = "file.txt"
  }
}

# Every file on the router, without the contents. The state holds the contents in
# plain text, so leave them out if you need only the names or sizes.
data "routeros_files" "list" {
  include_contents = false
}
