package activity

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var antigravityMCP = regexp.MustCompile(`^mcp_([a-zA-Z0-9-]{1,64})_[a-zA-Z0-9_-]{1,64}$`)
var antigravityServer = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)

// AntigravityCalls immediately reduces native tool parameters to safe metadata.
func AntigravityCalls(eventKey, session, model, at, path, project, machine string, offset int64, turn int, tools []any) []Record {
	var records []Record
	seen := make(map[string]bool)
	start, startErr := time.Parse(time.RFC3339Nano, at)
	for index, raw := range tools {
		call, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, ok := call["name"].(string)
		if !ok || name == "" {
			continue
		}
		id := "sequence:" + strconv.Itoa(index)
		if rawID, present := call["id"]; present {
			explicit := safeString(rawID)
			if explicit == "" {
				continue
			}
			id = "id:" + explicit
		}
		digest := sha256.Sum256([]byte(eventKey + "\x00" + id))
		key := hex.EncodeToString(digest[:])
		if seen[key] {
			continue
		}
		seen[key] = true
		kind, tool, server := antigravityTool(name, call)
		var files []File
		if kind == "read" || kind == "edit" {
			args, _ := toolArguments(call)
			var accesses []pathAccess
			for _, field := range []string{"file_path", "path", "directory", "target_file", "AbsolutePath", "TargetFile", "SearchDirectory", "DirectoryPath"} {
				if value := firstRaw(args[field]); value != "" {
					accesses = append(accesses, pathAccess{path: value, workdir: project, wrote: kind == "edit"})
				}
			}
			files = collectFiles(accesses, machine)
			for i := range files {
				files[i].BaseName = ""
			}
		}
		status := ""
		switch call["status"] {
		case "completed", "failed", "started":
			status = call["status"].(string)
		}
		var completed string
		if startErr == nil && (status == "completed" || status == "failed") {
			end, err := time.Parse(time.RFC3339Nano, safeString(call["completed_at"]))
			if err == nil && !end.Before(start) {
				completed = end.UTC().Format(time.RFC3339Nano)
			}
		}
		records = append(records, Record{
			Key: key, Client: "antigravity", SessionID: session, Model: model, Tool: tool,
			StartedAt: at, CompletedAt: completed, Status: status, SourcePath: path, SourceOffset: offset,
			TurnIndex: turn, ToolKind: kind, MCPServer: server, Files: files,
		})
	}
	return records
}

func antigravityTool(name string, call map[string]any) (kind, tool, server string) {
	switch name {
	case "read_file", "view_file", "grep_search", "list_dir", "find_by_name":
		return "read", name, ""
	case "write_file", "edit_file", "write_to_file", "replace_file_content", "multi_replace_file_content":
		return "edit", name, ""
	case "run_command":
		return "bash", name, ""
	case "call_mcp_tool":
		args, _ := toolArguments(call)
		server := firstSafe(call["server"], args["server"])
		if !antigravityServer.MatchString(server) {
			server = ""
		}
		return "mcp", name, server
	case "enter_plan_mode", "exit_plan_mode", "update_steps", "invoke_subagent", "manage_task":
		return "other", name, ""
	default:
		if parts := antigravityMCP.FindStringSubmatch(name); len(parts) == 2 {
			return "mcp", "call_mcp_tool", strings.ToLower(parts[1])
		}
		return "other", "other", ""
	}
}
