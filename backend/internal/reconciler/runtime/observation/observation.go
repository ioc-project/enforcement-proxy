// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package observation

import (
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

func EnvironmentKeys() []string {
	return []string{"OTEL_EXPORTER_OTLP_CERTIFICATE", "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE", "OTEL_EXPORTER_OTLP_CLIENT_KEY", "OTLP_HTTP_ENDPOINT", "NOA_MODERATOR_URL", "AGENT_ID", "AI_GATEWAY_BASE_URL", "A2A_HTTP_URLS", "HTTP_CA_FILE", "HTTP_CERT_FILE", "HTTP_KEY_FILE", "MAS_ID", "MCP_CONTROL_URL", "MCP_SERVER_HOST", "MCP_SERVER_ID", "MCP_SERVER_PORT", "MCP_SERVER_URL", "OPENAI_BASE_URL", "WORKSPACE", "SHADI_LISTEN_PORT", "SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE", "SHADI_MCP_TOOLS", "SHADI_LOCAL_AGENT", "SHADI_PEERS", "HOST_ROLE", "HOST_EXECUTOR_URL", "MCP_ROLE", "SHADI_VERIFIER_CONFIG", "SHADI_VERIFIER_TLS_CA_FILE", "SHADI_VERIFIER_TLS_CERT_FILE", "SHADI_VERIFIER_TLS_KEY_FILE", "SHADI_VERIFIER_ADDRESS", "ENFORCEMENT_FAILURE_POSTURE"}
}

type Mount struct {
	Type   string `json:"type"`
	Source string `json:"source"`
	Target string `json:"target"`
	RW     *bool  `json:"rw"`
}

func NormalizeDesktopMounts(mounts []Mount, desktop bool) {
	if !desktop {
		return
	}
	for i := range mounts {
		if mounts[i].Type == "bind" && strings.HasPrefix(mounts[i].Source, "/host_mnt/") {
			mounts[i].Source = strings.TrimPrefix(mounts[i].Source, "/host_mnt")
		}
	}
}

type Inspection struct {
	Sysctls      map[string]string `json:"sysctls"`
	Privileged   *bool             `json:"privileged"`
	CapAdd       []string          `json:"cap_add"`
	CapDrop      []string          `json:"cap_drop"`
	SecurityOpt  []string          `json:"security_opt"`
	IPCMode      string            `json:"ipc_mode"`
	Devices      int               `json:"devices"`
	ID           string            `json:"id"`
	Project      string            `json:"project"`
	Service      string            `json:"service"`
	WorkingDir   string            `json:"working_dir"`
	ConfigFiles  string            `json:"config_files"`
	Oneoff       string            `json:"oneoff"`
	State        string            `json:"state"`
	Running      *bool             `json:"running"`
	Health       string            `json:"health"`
	Errored      *bool             `json:"errored"`
	StartedAt    time.Time         `json:"started_at"`
	RestartCount int               `json:"restart_count"`
	NetworkMode  string            `json:"network_mode"`
	PIDMode      *string           `json:"pid_mode"`
	TmpfsTargets []string          `json:"tmpfs_targets"`
	StartupTmpfs *string           `json:"startup_tmpfs"`
	Networks     []docker.Network  `json:"networks"`
	Environment  []string          `json:"environment"`
	Mounts       []Mount           `json:"mounts"`
	ImageID      string            `json:"image_id"`
	Path         string            `json:"path"`
	Args         []string          `json:"args"`
}

// The Docker process itself filters environment values. Neither complete Env,
// application arguments, health logs nor arbitrary labels leave that process.
func InspectFormat(gateway string, protectedServices ...string) string {
	var selected []string
	for _, key := range EnvironmentKeys() {
		selected = append(selected, "(eq (index (split . \"=\") 0) "+strconv.Quote(key)+")")
	}
	format := `{"sysctls":{{json (index .HostConfig "Sysctls")}},"privileged":{{json .HostConfig.Privileged}},"cap_add":{{json .HostConfig.CapAdd}},"cap_drop":{{json .HostConfig.CapDrop}},"security_opt":{{json .HostConfig.SecurityOpt}},"ipc_mode":{{json .HostConfig.IpcMode}},"devices":{{with (index .HostConfig "Devices")}}{{len .}}{{else}}0{{end}},"image_id":{{json .Image}},"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"config_files":{{json (index .Config.Labels "com.docker.compose.project.config_files")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"state":{{json .State.Status}},"running":{{json .State.Running}},"health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"errored":{{if .State.Error}}true{{else}}false{{end}},"started_at":{{json .State.StartedAt}},"restart_count":{{json .RestartCount}},"network_mode":{{json .HostConfig.NetworkMode}},"pid_mode":{{json .HostConfig.PidMode}},"startup_tmpfs":{{with (index .HostConfig "Tmpfs")}}{{json (index . "/ioc-startup/process")}}{{else}}null{{end}},"tmpfs_targets":[{{$firstTmpfs := true}}{{range $target, $options := (index .HostConfig "Tmpfs")}}{{if $firstTmpfs}}{{$firstTmpfs = false}}{{else}},{{end}}{{json $target}}{{end}}],"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}],"environment":[{{$firstEnv := true}}{{range .Config.Env}}{{if or ` + strings.Join(selected, " ") + `}}{{if $firstEnv}}{{$firstEnv = false}}{{else}},{{end}}{{json .}}{{end}}{{end}}],"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}],"path":{{if eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway) + `}}{{json .Path}}{{else}}""{{end}},"args":{{if eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway) + `}}{{json .Args}}{{else}}[]{{end}}}`
	if len(protectedServices) > 0 {
		original := `eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway)
		terms := []string{"(" + original + ")"}
		for _, service := range protectedServices {
			terms = append(terms, `(eq (index .Config.Labels "com.docker.compose.service") `+strconv.Quote(service)+`)`)
		}
		format = strings.ReplaceAll(format, original, "or "+strings.Join(terms, " "))
	}
	return format
}

const ImageStartupProjection = `{"id":{{json .Id}},"entrypoint":{{json (index .Config "Entrypoint")}},"command":{{json (index .Config "Cmd")}},"os":{{json .Os}},"architecture":{{json .Architecture}},"healthcheck":{{with (index .Config "Healthcheck")}}{{with (index . "Test")}}{{if ne (index . 0) "NONE"}}true{{else}}false{{end}}{{else}}false{{end}}{{else}}false{{end}}}`

const EventProjection = `{"project":{{json (index .Actor.Attributes "com.docker.compose.project")}},"type":{{json .Type}},"action":{{json .Action}}}`

func ScopedEvent(raw []byte, project string) bool {
	if len(raw) > 65536 {
		return false
	}
	var event struct {
		Project string `json:"project"`
		Type    string `json:"type"`
		Action  string `json:"action"`
	}
	if contract.StrictJSON(raw, &event) != nil {
		return false
	}
	if event.Project != project || (event.Type != "container" && event.Type != "network") {
		return false
	}
	if strings.HasPrefix(event.Action, "health_status:") {
		return true
	}
	for _, action := range []string{"create", "start", "stop", "die", "destroy", "restart", "update", "rename", "pause", "unpause", "oom", "kill", "connect", "disconnect"} {
		if action == event.Action {
			return true
		}
	}
	return false
}

func NotifyChange(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
