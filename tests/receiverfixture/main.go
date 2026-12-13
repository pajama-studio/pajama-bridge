// Synthetic local providers for tests/receiver.py. No networking, login or model.
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type obj = map[string]any

const session = "11111111-1111-4111-8111-111111111111"

func logCall(root, name string, value any) {
	f, e := os.OpenFile(filepath.Join(root, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		panic(e)
	}
	defer f.Close()
	json.NewEncoder(f).Encode(value)
}
func main() {
	root, _ := os.Getwd()
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	if filepath.Base(os.Args[0]) == "language_server.exe" {
		if len(os.Args) < 3 || os.Args[1] != "agentapi" {
			os.Exit(8)
		}
		os.Args = os.Args[1:]
	}
	api := os.Args[1] == "send-message" || os.Args[1] == "get-conversation-metadata"
	if api {
		root = os.Getenv("ANTIGRAVITY_EXECUTABLE_DATA_DIR")
	}
	if _, err := os.Stat(filepath.Join(root, ".test-provider")); err != nil {
		os.Exit(2)
	}
	status := func() string { b, _ := os.ReadFile(filepath.Join(root, "mode")); return string(b) }
	if api {
		if status() == "missing" {
			os.Exit(3)
		}
		if os.Args[1] == "send-message" {
			if len(os.Args) != 4 || os.Args[2] != session {
				os.Exit(5)
			}
			logCall(root, "notifications", os.Args[1:])
		}
		return
	}
	if os.Getenv("CODEX_THREAD_ID") != "" || os.Getenv("PAJAMA_BRIDGE_HOME") != "" || os.Getenv("OPENAI_API_KEY") != "" {
		os.Exit(7)
	}
	isACP := os.Args[1] == "acp"
	logCall(root, "launch", os.Args[1:])
	if strings.Contains(strings.Join(os.Args, " "), "skip-permissions") {
		os.Exit(6)
	}
	send := func(x obj) {
		if isACP {
			x["jsonrpc"] = "2.0"
		}
		json.NewEncoder(os.Stdout).Encode(x)
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var q obj
		if json.Unmarshal(scan.Bytes(), &q) != nil {
			os.Exit(2)
		}
		args := q["params"].(obj)
		reply := func(result obj) { send(obj{"id": q["id"], "result": result}) }
		event := func(method string, params obj) { send(obj{"method": method, "params": params}) }
		fail := func(code int) { send(obj{"id": q["id"], "error": obj{"code": code}}) }
		mode := status()
		switch q["method"] {
		case "initialize":
			if isACP {
				reply(obj{"protocolVersion": 1, "agentCapabilities": obj{"loadSession": true, "sessionCapabilities": obj{"list": obj{}}}})
			} else {
				reply(obj{"userAgent": "test"})
			}
		case "initialized":
			continue
		case "account/read":
			if mode == "login" {
				reply(obj{"requiresOpenaiAuth": true})
			} else {
				reply(obj{"account": obj{"type": "test"}})
			}
		case "thread/start", "thread/resume", "thread/read":
			if mode == "missing" {
				fail(-32600)
				continue
			}
			state, id, dir := "idle", session, root
			if mode == "active" {
				state = "active"
			}
			if mode == "wrong" {
				id = "22222222-2222-4222-8222-222222222222"
			}
			if mode == "workspace" {
				dir = filepath.Dir(root)
			}
			reply(obj{"thread": obj{"id": id, "cwd": dir, "status": obj{"type": state}}})
		case "session/list":
			if mode == "login" {
				fail(-32000)
				continue
			}
			reply(obj{"sessions": []obj{{"sessionId": session, "cwd": root}}})
		case "session/load", "session/new":
			if mode == "login" {
				fail(-32000)
				continue
			}
			reply(obj{"sessionId": session})
		case "session/prompt", "turn/start":
			kind := "input"
			if isACP {
				kind = "prompt"
			}
			text := args[kind].([]any)[0].(obj)["text"].(string)
			logCall(root, "received", text)
			if mode == "stall" {
				io.Copy(io.Discard, os.Stdin)
				return
			}
			if mode == "exit" {
				return
			}
			if mode == "slow" {
				time.Sleep(750 * time.Millisecond)
			}
			if mode == "approval" {
				send(obj{"id": 700, "method": "item/commandExecution/requestApproval"})
				continue
			}
			if isACP {
				event("session/update", obj{"sessionId": session, "update": obj{"sessionUpdate": "agent_message_chunk", "content": obj{"type": "text", "text": "ACK " + text}}})
				reply(obj{"stopReason": "end_turn"})
			} else {
				turn := "turn-" + time.Now().Format("150405.000000000")
				reply(obj{"turn": obj{"id": turn, "status": "inProgress"}})
				event("turn/completed", obj{"threadId": "not-this-thread", "turn": obj{"id": turn, "status": "failed"}})
				event("item/completed", obj{"threadId": session, "turnId": turn, "item": obj{"type": "agentMessage", "text": "ACK " + text}})
				event("turn/completed", obj{"threadId": session, "turn": obj{"id": turn, "status": "completed"}})
			}
		default:
			fail(-32601)
		}
	}
}
