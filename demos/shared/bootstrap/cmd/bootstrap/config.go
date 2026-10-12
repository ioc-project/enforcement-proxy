package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type bootstrapConfig struct {
	WorkspaceName  string `json:"workspace_name"`
	MASName        string `json:"mas_name"`
	MASDescription string `json:"mas_description"`
	CEType         string `json:"ce_type"`
	CEAddress      string `json:"ce_address"`
	MASIDFile      string `json:"mas_id_file"`
}

func loadBootstrapConfig(path string) (bootstrapConfig, error) {
	var config bootstrapConfig
	file, err := os.Open(path)
	if err != nil {
		return config, fmt.Errorf("open bootstrap configuration: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return config, fmt.Errorf("decode bootstrap configuration: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return config, fmt.Errorf("bootstrap configuration must contain one JSON object")
	}
	for key, value := range map[string]string{
		"workspace_name": config.WorkspaceName, "mas_name": config.MASName,
		"mas_description": config.MASDescription, "ce_type": config.CEType,
		"ce_address": config.CEAddress, "mas_id_file": config.MASIDFile,
	} {
		if strings.TrimSpace(value) == "" {
			return config, fmt.Errorf("bootstrap configuration requires %s", key)
		}
	}
	if !filepath.IsAbs(config.MASIDFile) {
		return config, fmt.Errorf("mas_id_file must be an absolute path")
	}
	return config, nil
}
