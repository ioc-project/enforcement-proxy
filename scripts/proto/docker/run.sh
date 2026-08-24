#!/bin/sh
set -eu

cd /workspace/backend/api/spec

buf format -w
buf generate
buf generate --template buf.gen.python.yaml
