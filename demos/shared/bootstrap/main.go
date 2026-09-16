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

const demoMASName = "openmic-enforcement-demo"

type managementClient struct {
	baseURL string
	client  *http.Client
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
func (c managementClient) ensureMAS() (string, string, error) {
	var workspaces struct {
		Workspaces []struct{ ID, Name string } `json:"workspaces"`
	}
	if err := c.getJSON("/api/workspaces", &workspaces); err != nil {
		return "", "", err
	}
	workspaceID := ""
	for _, workspace := range workspaces.Workspaces {
		if workspace.Name == "Default Workspace" {
			workspaceID = workspace.ID
			break
		}
	}
	if workspaceID == "" {
		return "", "", fmt.Errorf("Default Workspace not found")
	}
	var systems struct {
		Systems []struct{ ID, Name string } `json:"systems"`
	}
	path := "/api/workspaces/" + workspaceID + "/multi-agentic-systems"
	if err := c.getJSON(path, &systems); err != nil {
		return "", "", err
	}
	for _, system := range systems.Systems {
		if system.Name == demoMASName {
			return workspaceID, system.ID, nil
		}
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := c.postJSON(path, map[string]string{"name": demoMASName, "description": "Local OpenMic Fake CE demonstration"}, &created); err != nil {
		return "", "", err
	}
	return workspaceID, created.ID, nil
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
		if engine.CEType == "CASA" && engine.BaseURL == "http://demo-fake-ce:18000" {
			ceID = engine.ID
			break
		}
	}
	if ceID == "" {
		return fmt.Errorf("Fake CASA CE is not registered")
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
	baseURL := os.Getenv("MGMT_URL")
	if baseURL == "" {
		baseURL = "http://ioc-scale-cf-mgmt-svc:9000"
	}
	stateFile := os.Getenv("MAS_ID_FILE")
	if stateFile == "" {
		stateFile = "/demo-state/mas-id"
	}
	client := managementClient{baseURL: baseURL, client: &http.Client{Timeout: 5 * time.Second}}
	var workspaceID, masID string
	var err error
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
	if err := os.MkdirAll(filepath.Dir(stateFile), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte(masID+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("demo MAS ready: %s", masID)
}
