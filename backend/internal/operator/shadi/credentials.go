// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"

	corev1 "k8s.io/api/core/v1"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

const CredentialWait = "from pathlib import Path; import time\nwhile not Path('/credentials/.ready').is_file(): time.sleep(0.1)"

const CredentialInstallScript = `import os,sys,tarfile
from pathlib import Path
allowed={'provider.json','host.json','mcp.json','seed','did','members','ca.crt','client.crt','client.key','mcp-secret'}
seen=set();root=Path('/credentials')
archive=tarfile.open(fileobj=sys.stdin.buffer,mode='r|*')
for item in archive:
 if item.name not in allowed or item.name in seen or not item.isfile() or item.size>1048576: raise SystemExit(2)
 seen.add(item.name);data=archive.extractfile(item).read(1048577)
 if len(data)!=item.size: raise SystemExit(2)
 target=root/('.pending-'+item.name)
 fd=os.open(target,os.O_WRONLY|os.O_CREAT|os.O_TRUNC|os.O_NOFOLLOW,0o400)
 with os.fdopen(fd,'wb') as output: output.write(data);output.flush();os.fsync(output.fileno())
 os.replace(target,root/item.name)
if not {'seed','did','members','ca.crt','client.crt','client.key'}<=seen or not ({'host.json','mcp.json'}&seen): raise SystemExit(2)
ready=root/'.ready';ready.write_text('ready');print('ready')
`

func CredentialArchive(files map[string][]byte) (*bytes.Buffer, error) {
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	total := 0
	for _, key := range keys {
		raw := files[key]
		if path.Base(key) != key || !CredentialFile(key) || len(raw) > 1024*1024 {
			return nil, fmt.Errorf("invalid credential directory")
		}
		total += len(raw)
		if total > 4*1024*1024 {
			return nil, fmt.Errorf("credential directory exceeds limit")
		}
		if err := writer.WriteHeader(&tar.Header{Name: key, Mode: 0400, Size: int64(len(raw)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := writer.Write(raw); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return &archive, nil
}

func CredentialFile(name string) bool {
	switch name {
	case "provider.json", "host.json", "mcp.json", "seed", "did", "members", "ca.crt", "client.crt", "client.key", "mcp-secret":
		return true
	}
	return false
}

func InitName(host string) string { return "ioc-shadi-init-" + common.Hash([]byte(host))[:12] }

func EqualInit(actual, expected corev1.Container) bool {
	actual.Resources = corev1.ResourceRequirements{}
	expected.Resources = corev1.ResourceRequirements{}
	a, _ := json.Marshal(actual)
	b, _ := json.Marshal(expected)
	return bytes.Equal(a, b)
}

func DirectoryName(binding, generation, host string) string {
	return binding + "-" + common.Hash([]byte(host))[:8] + "-" + generation[:12]
}
