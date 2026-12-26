// Command hp531probe exercises FreeBSD Unix-domain-socket peer credentials,
// socket permissions, a bounded typed JSON frame protocol, and os.Root path
// confinement for the HP-531 rootless-helper design spike.
// cspell:ignore resp Xucred PEERCRED Ngroups
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	protocolVersion = 1
	maxFrameBytes   = 64 * 1024
)

type request struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	Path    string `json:"path,omitempty"`
}

type response struct {
	OK        bool     `json:"ok"`
	Op        string   `json:"op"`
	PeerUID   uint32   `json:"peer_uid"`
	PeerGID   uint32   `json:"peer_gid"`
	Groups    []uint32 `json:"groups,omitempty"`
	Content   string   `json:"content,omitempty"`
	Error     string   `json:"error,omitempty"`
	ErrorText string   `json:"error_text,omitempty"`
}

type peerInfo struct {
	UID    uint32
	GID    uint32
	Groups []uint32
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: hp531probe server|client [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "server":
		runServer(os.Args[2:])
	case "client":
		runClient(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", os.Args[1])
		os.Exit(2)
	}
}

func runServer(args []string) {
	flags := flag.NewFlagSet("server", flag.ExitOnError)
	socketPath := flags.String("socket", "", "Unix socket path")
	rootDir := flags.String("root", "", "managed root directory")
	allowed := flags.String("allow", "0", "comma-separated allowed effective UIDs")
	socketMode := flags.Uint("socket-mode", 0o660, "socket permission bits")
	socketGID := flags.Int("socket-gid", -1, "socket group ID (-1 leaves unchanged)")
	_ = flags.Parse(args)
	if *socketPath == "" || *rootDir == "" {
		fmt.Fprintln(os.Stderr, "server requires -socket and -root")
		os.Exit(2)
	}
	allowSet := parseUIDs(*allowed)
	if len(allowSet) == 0 {
		fmt.Fprintln(os.Stderr, "server requires at least one allowed UID")
		os.Exit(2)
	}

	if err := os.MkdirAll(filepath.Dir(*socketPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir socket dir: %v\n", err)
		os.Exit(1)
	}
	if err := os.Remove(*socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "remove stale socket: %v\n", err)
		os.Exit(1)
	}
	addr := &net.UnixAddr{Name: *socketPath, Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen: %v\n", err)
		os.Exit(1)
	}
	defer listener.Close()
	if err := os.Chmod(*socketPath, os.FileMode(*socketMode)); err != nil {
		fmt.Fprintf(os.Stderr, "chmod socket: %v\n", err)
		os.Exit(1)
	}
	if *socketGID >= 0 {
		if err := os.Chown(*socketPath, 0, *socketGID); err != nil {
			fmt.Fprintf(os.Stderr, "chown socket: %v\n", err)
			os.Exit(1)
		}
	}
	root, err := os.OpenRoot(*rootDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open managed root: %v\n", err)
		os.Exit(1)
	}
	defer root.Close()
	logEvent("server_listening", map[string]any{
		"socket": *socketPath, "mode": fmt.Sprintf("%04o", *socketMode),
		"socket_gid": *socketGID, "root": *rootDir, "allowed_uids": sortedUIDs(allowSet),
		"protocol_version": protocolVersion, "max_frame_bytes": maxFrameBytes,
	})
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			fmt.Fprintf(os.Stderr, "accept: %v\n", err)
			os.Exit(1)
		}
		handleConn(conn, root, allowSet)
		_ = conn.Close()
	}
}

func handleConn(conn *net.UnixConn, root *os.Root, allowSet map[uint32]bool) {
	peer, err := peerCredentials(conn)
	if err != nil {
		logEvent("peer_credentials_error", map[string]any{"error": sanitizeError(err)})
		_ = writeResponse(conn, response{OK: false, Error: "peer_credentials_unavailable", ErrorText: sanitizeError(err)})
		return
	}
	baseLog := map[string]any{
		"peer_uid": peer.UID, "peer_gid": peer.GID, "peer_groups": peer.Groups,
	}
	if !allowSet[peer.UID] {
		logEvent("request_denied", baseLog)
		_ = writeResponse(conn, response{OK: false, Op: "", PeerUID: peer.UID, PeerGID: peer.GID, Groups: peer.Groups, Error: "unauthorized", ErrorText: "peer uid is not allowed"})
		return
	}

	payload, err := readFrame(conn)
	if err != nil {
		code := "protocol_error"
		if errors.Is(err, errFrameTooLarge) {
			code = "frame_too_large"
		}
		logEvent("request_rejected", merge(baseLog, map[string]any{"error": code, "error_text": sanitizeError(err)}))
		_ = writeResponse(conn, response{OK: false, PeerUID: peer.UID, PeerGID: peer.GID, Groups: peer.Groups, Error: code, ErrorText: sanitizeError(err)})
		return
	}
	var req request
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		logEvent("request_rejected", merge(baseLog, map[string]any{"error": "bad_json", "error_text": sanitizeError(err)}))
		_ = writeResponse(conn, response{OK: false, PeerUID: peer.UID, PeerGID: peer.GID, Groups: peer.Groups, Error: "bad_json", ErrorText: sanitizeError(err)})
		return
	}
	resp := response{Op: req.Op, PeerUID: peer.UID, PeerGID: peer.GID, Groups: peer.Groups}
	if req.Version != protocolVersion {
		resp.Error = "bad_version"
		resp.ErrorText = fmt.Sprintf("want protocol version %d", protocolVersion)
	} else {
		switch req.Op {
		case "whoami":
			resp.OK = true
		case "read":
			validateAndRead(root, req.Path, &resp)
		default:
			resp.Error = "unknown_operation"
			resp.ErrorText = "operation is not in the typed allowlist"
		}
	}
	logEvent("request_handled", merge(baseLog, map[string]any{
		"op": req.Op, "path": req.Path, "ok": resp.OK, "error": resp.Error,
	}))
	_ = writeResponse(conn, resp)
}

func validateAndRead(root *os.Root, path string, resp *response) {
	if path == "" || strings.ContainsRune(path, 0) || filepath.IsAbs(path) {
		resp.Error = "invalid_path"
		resp.ErrorText = "path must be a non-empty relative path"
		return
	}
	clean := filepath.Clean(path)
	if clean == ".." || strings.HasPrefix(clean, "../") || clean == "." {
		resp.Error = "invalid_path"
		resp.ErrorText = "path escapes or names the managed root"
		return
	}
	file, err := root.Open(clean)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			resp.Error = "not_found"
		case strings.Contains(err.Error(), "escapes") || errors.Is(err, fs.ErrPermission):
			resp.Error = "path_escape"
		default:
			resp.Error = "read_failed"
		}
		resp.ErrorText = sanitizeError(err)
		return
	}
	defer file.Close()
	limited := io.LimitReader(file, 4097)
	data, err := io.ReadAll(limited)
	if err != nil {
		resp.Error = "read_failed"
		resp.ErrorText = sanitizeError(err)
		return
	}
	if len(data) > 4096 {
		resp.Error = "too_large"
		resp.ErrorText = "requested file exceeds 4096-byte probe limit"
		return
	}
	resp.OK = true
	resp.Content = string(data)
}

func runClient(args []string) {
	flags := flag.NewFlagSet("client", flag.ExitOnError)
	socketPath := flags.String("socket", "", "Unix socket path")
	op := flags.String("op", "whoami", "operation")
	path := flags.String("path", "", "request path")
	malformed := flags.Bool("malformed", false, "send malformed JSON")
	oversize := flags.Bool("oversize", false, "send an oversized frame")
	claimedUID := flags.String("claimed-uid", "", "send a forged uid field to test strict decoding")
	_ = flags.Parse(args)
	if *socketPath == "" {
		fmt.Fprintln(os.Stderr, "client requires -socket")
		os.Exit(2)
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: *socketPath, Net: "unix"})
	if err != nil {
		fmt.Printf("connect_error: %s\n", sanitizeError(err))
		os.Exit(3)
	}
	defer conn.Close()

	var payload []byte
	switch {
	case *malformed:
		payload = []byte(`{"v":1,"op":`)
	case *oversize:
		payload = make([]byte, maxFrameBytes+1)
		for index := range payload {
			payload[index] = ' '
		}
	default:
		req := map[string]any{"v": protocolVersion, "op": *op}
		if *path != "" {
			req["path"] = *path
		}
		if *claimedUID != "" {
			req["claimed_uid"] = *claimedUID
		}
		payload, err = json.Marshal(req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal request: %v\n", err)
			os.Exit(2)
		}
	}
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, uint32(len(payload)))
	_, writeErr := conn.Write(append(header, payload...))
	if writeErr != nil {
		fmt.Printf("write_error: %s\n", sanitizeError(writeErr))
	}
	body, readErr := readFrame(conn)
	if readErr != nil {
		fmt.Printf("read_error: %s\n", sanitizeError(readErr))
		os.Exit(4)
	}
	var resp response
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Printf("decode_error: %s body=%s\n", sanitizeError(err), string(body))
		os.Exit(5)
	}
	out, _ := json.Marshal(resp)
	fmt.Println(string(out))
	if !resp.OK {
		os.Exit(6)
	}
}

var errFrameTooLarge = errors.New("frame exceeds bound")

func readFrame(r io.Reader) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header)
	if size > maxFrameBytes {
		return nil, fmt.Errorf("%w: %d > %d", errFrameTooLarge, size, maxFrameBytes)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func writeResponse(conn *net.UnixConn, resp response) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, uint32(len(payload)))
	_, err = conn.Write(append(header, payload...))
	return err
}

func peerCredentials(conn *net.UnixConn) (peerInfo, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return peerInfo{}, err
	}
	var cred *unix.Xucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return peerInfo{}, err
	}
	if credErr != nil {
		return peerInfo{}, credErr
	}
	groups := make([]uint32, 0, cred.Ngroups)
	for index := 0; index < int(cred.Ngroups) && index < len(cred.Groups); index++ {
		groups = append(groups, cred.Groups[index])
	}
	gid := uint32(0)
	if len(groups) > 0 {
		gid = groups[0]
	}
	return peerInfo{UID: cred.Uid, GID: gid, Groups: groups}, nil
}

func parseUIDs(value string) map[uint32]bool {
	out := make(map[uint32]bool)
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		uid, err := strconv.ParseUint(part, 10, 32)
		if err == nil {
			out[uint32(uid)] = true
		}
	}
	return out
}

func sortedUIDs(values map[uint32]bool) []uint32 {
	out := make([]uint32, 0, len(values))
	for uid := range values {
		out = append(out, uid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
