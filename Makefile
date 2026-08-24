PROTO_IMAGE ?= ioc-scaling-enforcement-proxy-buf

.PHONY: proto proto-lint proto-check

proto: ## Format protos and regenerate Go and Python gRPC stubs
	docker build -f scripts/proto/docker/Dockerfile.buf -t $(PROTO_IMAGE) .
	docker run --rm -v "$(CURDIR):/workspace" $(PROTO_IMAGE) sh /workspace/scripts/proto/docker/run.sh

proto-lint: ## Lint the protobuf module
	docker build -f scripts/proto/docker/Dockerfile.buf -t $(PROTO_IMAGE) .
	docker run --rm -v "$(CURDIR):/workspace" $(PROTO_IMAGE) sh -c 'cd /workspace/backend/api/spec && buf lint'

proto-check: proto-lint proto ## Verify generation and generated Go stubs
	git diff --exit-code -- backend/api/server sdk/python
	test -z "$$(git status --porcelain --untracked-files=all -- backend/api/server sdk/python)"
	cd backend && go test ./...
