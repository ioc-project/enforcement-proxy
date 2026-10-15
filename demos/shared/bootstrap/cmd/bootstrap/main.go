// demo-bootstrap creates or reuses the MAS used exclusively by this local demo.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type managementClient struct {
	baseURL string
	client  *http.Client
	config  bootstrapConfig
}

func (c managementClient) getJSON(path string, target any) error {
	response, err := c.client.Get(c.baseURL + path)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("GET %s: %d: %s", path, response.StatusCode, string(data))
	}
	return json.NewDecoder(response.Body).Decode(target)
}
func (c managementClient) postJSON(path string, value, target any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	response, err := c.client.Post(c.baseURL+path, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("POST %s: %d: %s", path, response.StatusCode, string(data))
	}
	return json.NewDecoder(response.Body).Decode(target)
}
func (c managementClient) putJSON(path string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPut, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("PUT %s: %d: %s", path, response.StatusCode, string(data))
	}
	return nil
}
func (c managementClient) ensureMAS() (string, string, error) {
	var workspaces struct {
		Workspaces []struct {
			ID, Name string
			CFNID    string `json:"cfn_id"`
		} `json:"workspaces"`
	}
	if err := c.getJSON("/api/workspaces", &workspaces); err != nil {
		return "", "", err
	}
	workspaceID, workspaceCFNID := "", ""
	for _, workspace := range workspaces.Workspaces {
		if workspace.Name == c.config.WorkspaceName {
			workspaceID = workspace.ID
			workspaceCFNID = workspace.CFNID
			break
		}
	}
	if workspaceID == "" {
		return "", "", fmt.Errorf("workspace %q not found", c.config.WorkspaceName)
	}
	var nodes struct {
		Nodes []struct {
			ID, Name, Status string
		} `json:"nodes"`
	}
	if err := c.getJSON("/api/cognition-fabric-nodes", &nodes); err != nil {
		return "", "", err
	}
	cfnName := os.Getenv("CFN_NAME")
	cfnID := ""
	for _, node := range nodes.Nodes {
		if node.Status == "online" && (cfnName == "" || node.Name == cfnName) {
			if cfnID != "" {
				return "", "", fmt.Errorf("multiple online CFNs match %q", cfnName)
			}
			cfnID = node.ID
		}
	}
	if cfnID == "" {
		return "", "", fmt.Errorf("no online CFN matches %q", cfnName)
	}
	if workspaceCFNID != cfnID {
		if err := c.putJSON("/api/workspaces/"+workspaceID, map[string]string{"cfn_id": cfnID}); err != nil {
			return "", "", err
		}
	}
	var systems struct {
		Systems []struct {
			ID, Name string
			Agents   []map[string]any `json:"agents"`
		} `json:"systems"`
	}
	path := "/api/workspaces/" + workspaceID + "/multi-agentic-systems"
	if err := c.getJSON(path, &systems); err != nil {
		return "", "", err
	}
	for _, system := range systems.Systems {
		if system.Name == c.config.MASName {
			if err := c.ensureAgents(path+"/"+system.ID, system.Agents); err != nil {
				return "", "", err
			}
			return workspaceID, system.ID, nil
		}
	}
	var created struct {
		ID string `json:"id"`
	}
	request := map[string]any{"name": c.config.MASName, "description": c.config.MASDescription}
	if len(c.config.Agents) > 0 {
		request["agents"] = c.config.Agents
	}
	if err := c.postJSON(path, request, &created); err != nil {
		return "", "", err
	}
	return workspaceID, created.ID, nil
}

// ensureAgents adds the configured agents a MAS created earlier does not list yet. The update sends
// the agents it already has first, unchanged, so nothing registered by hand is dropped.
func (c managementClient) ensureAgents(masPath string, existing []map[string]any) error {
	listed := map[string]bool{}
	for _, agent := range existing {
		if id, ok := agent["agent_id"].(string); ok {
			listed[id] = true
		}
	}
	agents := append([]map[string]any{}, existing...)
	for _, agent := range c.config.Agents {
		if listed[agent.AgentID] {
			continue
		}
		entry := map[string]any{"agent_id": agent.AgentID, "name": agent.Name}
		if agent.URL != "" {
			entry["url"] = agent.URL
		}
		agents = append(agents, entry)
	}
	if len(agents) == len(existing) {
		return nil
	}
	return c.putJSON(masPath, map[string]any{"agents": agents})
}

func (c managementClient) ensureDemoCASA(workspaceID, masID string) error {
	var engines struct {
		Engines []struct {
			ID      string `json:"id"`
			CEType  string `json:"ce_type"`
			BaseURL string `json:"base_url"`
		} `json:"cognition_engines"`
	}
	if err := c.getJSON("/api/cognition-engines", &engines); err != nil {
		return err
	}
	ceID := ""
	for _, engine := range engines.Engines {
		if engine.CEType == c.config.CEType && engine.BaseURL == c.config.CEAddress {
			ceID = engine.ID
			break
		}
	}
	if ceID == "" {
		return fmt.Errorf("CE %q at %q is not registered", c.config.CEType, c.config.CEAddress)
	}
	body, _ := json.Marshal(map[string]string{"ce_id": ceID})
	response, err := c.client.Post(c.baseURL+"/api/workspaces/"+workspaceID+"/multi-agentic-systems/"+masID+"/cognition-engines", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("associate Fake CASA: %d: %s", response.StatusCode, string(data))
	}
	return nil
}

func main() {
	// bootstrap=no: the MAS and the CE association are created in the CFN UI, so this one-shot
	// must not touch the management plane or the MAS ID file. It stays in the Compose graph only
	// because the adapters wait for it.
	if os.Getenv("DEMO_BOOTSTRAP_SKIP") == "1" {
		log.Print("demo bootstrap skipped (DEMO_BOOTSTRAP_SKIP=1): MAS and CE are managed from the CFN UI")
		return
	}
	config, err := loadBootstrapConfig(os.Getenv("DEMO_BOOTSTRAP_CONFIG"))
	if err != nil {
		log.Fatal(err)
	}
	baseURL := os.Getenv("MGMT_URL")
	if baseURL == "" {
		baseURL = "http://ioc-scale-cf-mgmt-svc:9000"
	}
	client := managementClient{baseURL: baseURL, client: &http.Client{Timeout: 5 * time.Second}, config: config}
	var workspaceID, masID string
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		workspaceID, masID, err = client.ensureMAS()
		if err == nil {
			err = client.ensureDemoCASA(workspaceID, masID)
		}
		if err == nil {
			break
		}
		log.Printf("bootstrap pending: %v", err)
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(config.MASIDFile), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(config.MASIDFile, []byte(masID+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("demo MAS ready: %s", masID)
}
