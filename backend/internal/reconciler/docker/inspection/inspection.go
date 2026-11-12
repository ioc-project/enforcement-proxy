// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package inspection

type Container struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	State    string    `json:"state"`
	Health   string    `json:"health"`
	Networks []Network `json:"networks"`
}

type Network struct {
	Name              string   `json:"name"`
	NetworkID         string   `json:"network_id"`
	EndpointID        string   `json:"endpoint_id"`
	IPAddress         string   `json:"ip_address"`
	GlobalIPv6Address string   `json:"global_ipv6_address"`
	Aliases           []string `json:"aliases"`
}

// Only these fields leave the Docker process. In particular, environment,
// complete labels, health logs and State.Error text are never requested.
const Projection = `{"id":{{json .Id}},"name":{{json .Name}},"state":{{json .State.Status}},"health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"errored":{{if .State.Error}}true{{else}}false{{end}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"config_files":{{json (index .Config.Labels "com.docker.compose.project.config_files")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}]}`

type Record struct {
	Container
	Project     string `json:"project"`
	Service     string `json:"service"`
	WorkingDir  string `json:"working_dir"`
	ConfigFiles string `json:"config_files"`
	Oneoff      string `json:"oneoff"`
	Errored     *bool  `json:"errored"`
}
