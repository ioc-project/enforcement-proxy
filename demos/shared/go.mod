module github.com/cisco-eti/ioc-scaling-enforcement-proxy/demo

go 1.25.9

require github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend v0.0.0

require (
	github.com/cisco-eti/ioc-scale-cfn-svc v0.0.0-20260821165918-6226f5cb3017 // indirect
	github.com/google/uuid v1.6.0 // indirect
	golang.org/x/net v0.55.0 // indirect
	golang.org/x/sys v0.45.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
	google.golang.org/grpc v1.80.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend => ../../backend

replace github.com/cisco-eti/ioc-scale-cfn-svc => ../../../ioc-scale-cfn-svc
