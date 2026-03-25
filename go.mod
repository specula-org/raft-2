module github.com/goraft/raft

go 1.23.2

require (
	code.google.com/p/gogoprotobuf v0.0.0-00010101000000-000000000000
	code.google.com/p/goprotobuf v0.0.0-00010101000000-000000000000
	github.com/stretchr/testify v1.11.1
)

require (
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/stretchr/objx v0.5.2 // indirect
	google.golang.org/protobuf v1.33.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace (
	code.google.com/p/gogoprotobuf => github.com/gogo/protobuf v1.3.2
	code.google.com/p/goprotobuf => github.com/golang/protobuf v1.5.4
)
