package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

func registerContainerTools() {
	registerTool("image_build", "构建镜像（async：立即返回 imageId，用 image_list 查状态）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"tag":{"type":"string"},
			"dockerfile":{"type":"string","description":"默认 Dockerfile"},
			"context":{"type":"string","description":"构建上下文，默认 ."},
			"ref":{"type":"string"},
			"clientRequestId":{"type":"string"}
		},"required":["projectId","tag"],"additionalProperties":false}`, toolImageBuild)
	registerTool("image_list", "列出项目镜像与构建状态。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolImageList)
	registerTool("container_create", "基于已就绪镜像创建容器。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"imageId":{"type":"string"},
			"mode":{"type":"string","enum":["mount","clone"],"description":"默认 mount"},
			"name":{"type":"string"},
			"ref":{"type":"string"},
			"ports":{"type":"array","items":{"type":"string"}}
		},"required":["projectId","imageId"],"additionalProperties":false}`, toolContainerCreate)
	registerTool("container_start", "启动容器。", `{
		"type":"object","properties":{"containerId":{"type":"string"}},"required":["containerId"],"additionalProperties":false}`, toolContainerStart)
	registerTool("container_stop", "停止容器。", `{
		"type":"object","properties":{"containerId":{"type":"string"}},"required":["containerId"],"additionalProperties":false}`, toolContainerStop)
	registerTool("container_remove", "删除容器。", `{
		"type":"object","properties":{"containerId":{"type":"string"}},"required":["containerId"],"additionalProperties":false}`, toolContainerRemove)
	registerTool("container_list", "列出项目容器与状态。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolContainerList)
	registerTool("container_exec", "在运行中的容器内执行命令（async：立即返回 execId，用 container_logs 查输出/状态）。", `{
		"type":"object","properties":{
			"containerId":{"type":"string"},
			"command":{"type":"string"},
			"timeoutMs":{"type":"integer","minimum":1000,"maximum":3600000,"description":"默认 600000"},
			"clientRequestId":{"type":"string"}
		},"required":["containerId","command"],"additionalProperties":false}`, toolContainerExec)
	registerTool("container_logs", "读取容器日志；带 execId 时返回该次 exec 的输出与状态。", `{
		"type":"object","properties":{
			"containerId":{"type":"string"},
			"execId":{"type":"string"},
			"tail":{"type":"integer","minimum":1,"maximum":2000,"description":"默认 200"}
		},"required":["containerId"],"additionalProperties":false}`, toolContainerLogs)
}

// requireDocker resolves the docker runner and its availability.
func (a *App) requireDocker(ctx context.Context) (ports.DockerRunner, *shared.Error) {
	if a.docker == nil {
		return nil, shared.NewError(shared.CodeContainerUnavailable, "docker is not configured").
			WithHint("install and start docker, or start the hub with AG_FAKE_DOCKER=1 for E2E")
	}
	if !a.docker.Available(ctx) {
		return nil, shared.NewError(shared.CodeContainerUnavailable, "docker is not available").
			WithHint("install and start docker (docker version must succeed)")
	}
	return a.docker, nil
}

func (a *App) backgroundCtx() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) idemGet(key string) (string, bool) {
	a.idemMu.Lock()
	defer a.idemMu.Unlock()
	v, ok := a.idem[key]
	return v, ok
}

func (a *App) idemSet(key, value string) {
	a.idemMu.Lock()
	defer a.idemMu.Unlock()
	if len(a.idem) > 2048 {
		a.idem = map[string]string{}
	}
	a.idem[key] = value
}

func idemKey(agentID, tool, clientRequestID string) string {
	if clientRequestID == "" {
		return ""
	}
	return agentID + "|" + tool + "|" + clientRequestID
}

// acquireAsync reserves one async slot without blocking (D3: ASYNC_BUSY).
func acquireAsync(sem chan struct{}) bool {
	select {
	case sem <- struct{}{}:
		return true
	default:
		return false
	}
}

// writeAsyncLog writes an async tool log below <data>/logs/<kind>/.
func (a *App) writeAsyncLog(kind, id, content string) string {
	dir := filepath.Join(a.dataDir, "logs", kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, id+".log")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return ""
	}
	return path
}

// ----- image tools -----

func toolImageBuild(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID       string `json:"projectId"`
		Tag             string `json:"tag"`
		Dockerfile      string `json:"dockerfile"`
		Context         string `json:"context"`
		Ref             string `json:"ref"`
		ClientRequestID string `json:"clientRequestId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Tag) == "" {
		return nil, shared.BadArg("tag is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	project, err := a.requireProject(ctx, args.ProjectID)
	if err != nil {
		return nil, err
	}
	// Resolve context/dockerfile against the project repo (B7 real smoke):
	// docker runs with the hub's cwd, so relative paths must be absolute.
	if a.workspace == nil {
		return nil, shared.InternalErr("workspace manager is not configured")
	}
	if err := a.ensureProjectRepo(ctx, project); err != nil {
		return nil, err
	}
	repoDir := a.workspace.RepoDirForMount(project.ID)
	resolvedDockerfile := resolveRepoPath(repoDir, args.Dockerfile, "Dockerfile")
	resolvedContext := resolveRepoPath(repoDir, args.Context, ".")
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	key := idemKey(agentID, "image_build", args.ClientRequestID)
	if key != "" {
		if imageID, ok := a.idemGet(key); ok {
			return map[string]any{"imageId": imageID, "status": shared.ImageBuilding, "existing": true}, nil
		}
	}
	// Same tag already building: return the existing image (D3 §2.3).
	images, err := a.store.ListImages(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	for _, image := range images {
		if image.Tag == args.Tag && image.Status == shared.ImageBuilding {
			return map[string]any{"imageId": image.ID, "status": image.Status, "existing": true}, nil
		}
	}
	if !acquireAsync(a.buildSem) {
		return nil, shared.NewError(shared.CodeAsyncBusy, "image build concurrency limit reached").
			WithHint("wait for the running build to finish, then retry")
	}
	now := nowString()
	image := shared.Image{
		ID:          id.New("img"),
		ProjectID:   args.ProjectID,
		Tag:         args.Tag,
		Dockerfile:  resolvedDockerfile,
		ContextPath: resolvedContext,
		Ref:         args.Ref,
		Status:      shared.ImageBuilding,
		CreatedAt:   now,
	}
	if err := a.store.CreateImage(ctx, image); err != nil {
		<-a.buildSem
		return nil, internal(err)
	}
	if key != "" {
		a.idemSet(key, image.ID)
	}
	go func() {
		defer func() { <-a.buildSem }()
		buildCtx, cancel := context.WithTimeout(a.backgroundCtx(), 30*time.Minute)
		defer cancel()
		buildErr := docker.Build(buildCtx, ports.DockerBuildRequest{
			ProjectID: image.ProjectID, ImageID: image.ID, Tag: image.Tag,
			Dockerfile: image.Dockerfile, ContextPath: image.ContextPath, Ref: image.Ref,
		})
		errMsg, status := "", shared.ImageReady
		if buildErr != nil {
			status = shared.ImageFailed
			errMsg = buildErr.Error()
		}
		logPath := a.writeAsyncLog("images", image.ID, fmt.Sprintf("status=%s\ntag=%s\nerror=%s\n", status, image.Tag, errMsg))
		if err := a.store.UpdateImageStatus(context.Background(), image.ID, status, errMsg, logPath, nowString()); err != nil {
			a.log.Warn("update image status failed", "imageId", image.ID, "error", err)
		}
	}()
	return map[string]any{
		"imageId": image.ID,
		"status":  shared.ImageBuilding,
		"hint":    "用 image_list {projectId} 查状态；building→ready|failed",
	}, nil
}

func toolImageList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	images, err := a.store.ListImages(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	if images == nil {
		images = []shared.Image{}
	}
	return map[string]any{"images": images}, nil
}

// ----- container lifecycle -----

func containerByID(ctx context.Context, a *App, containerID string) (shared.Container, *shared.Error) {
	container, found, err := a.store.GetContainer(ctx, containerID)
	if err != nil {
		return shared.Container{}, internal(err)
	}
	if !found {
		return shared.Container{}, shared.NotFound("container not found")
	}
	return container, nil
}

func toolContainerCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string   `json:"projectId"`
		ImageID   string   `json:"imageId"`
		Mode      string   `json:"mode"`
		Name      string   `json:"name"`
		Ref       string   `json:"ref"`
		Ports     []string `json:"ports"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	project, err := a.requireProject(ctx, args.ProjectID)
	if err != nil {
		return nil, err
	}
	image, found, err := a.store.GetImage(ctx, args.ImageID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("image not found")
	}
	if image.Status != shared.ImageReady {
		return nil, shared.Conflict("image is not ready (status=" + image.Status + ")")
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	mode := args.Mode
	if mode == "" {
		mode = "mount"
	}
	if mode != "mount" && mode != "clone" {
		return nil, shared.BadArg("mode must be mount|clone")
	}
	// B2: ensure the project base repo exists, then bind/clone it into the
	// container (/workspace) per the D3 §2.1 mount/clone semantics.
	if err := a.ensureProjectRepo(ctx, project); err != nil {
		return nil, shared.NewError(shared.CodeToolFailed, err.Error()).
			WithHint("containers need the project workspace repo (git in PATH)")
	}
	repoDir := a.workspace.RepoDirForMount(args.ProjectID)
	runReq := ports.DockerRunRequest{
		ContainerID: id.New("ct"), ImageRef: image.Tag, Name: args.Name,
		Mode: mode, Ref: args.Ref,
	}
	if mode == "mount" {
		runReq.Mounts = []string{repoDir + ":/workspace"}
	} else {
		runReq.CloneFrom = repoDir
	}

	// Port allocation from project container_config.ports (or OS ephemeral),
	// uniqueness checked across the project's live containers.
	a.containerPortMu.Lock()
	allocatedPorts, perr := a.allocateContainerPorts(ctx, project, args.Ports)
	if perr != nil {
		a.containerPortMu.Unlock()
		return nil, perr
	}
	a.containerPortMu.Unlock()
	runReq.Ports = allocatedPorts

	now := nowString()
	container := shared.Container{
		ID:        runReq.ContainerID,
		ProjectID: args.ProjectID,
		ImageID:   image.ID,
		Name:      args.Name,
		Mode:      mode,
		Ref:       args.Ref,
		Status:    shared.ContainerCreated,
		Ports:     json.RawMessage("[]"),
		CreatedBy: agentID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if len(allocatedPorts) > 0 {
		portsJSON, _ := json.Marshal(allocatedPorts)
		container.Ports = json.RawMessage(portsJSON)
	}
	dockerID, err := docker.Run(ctx, runReq)
	if err != nil {
		return nil, shared.NewError(shared.CodeToolFailed, "docker create failed: "+err.Error()).WithRetryable()
	}
	container.DockerID = dockerID
	if err := a.store.CreateContainer(ctx, container); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "container.create", container.ID, map[string]any{"projectId": container.ProjectID, "imageId": image.ID})
	return container, nil
}

func toolContainerStart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ContainerID string `json:"containerId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	container, cerr := containerByID(ctx, a, args.ContainerID)
	if cerr != nil {
		return nil, cerr
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	if err := docker.Start(ctx, container.DockerID); err != nil {
		return nil, shared.NewError(shared.CodeToolFailed, "docker start failed: "+err.Error()).WithRetryable()
	}
	now := nowString()
	if err := a.store.UpdateContainerStatus(ctx, container.ID, shared.ContainerRunning, now); err != nil {
		return nil, internal(err)
	}
	container.Status = shared.ContainerRunning
	container.UpdatedAt = now
	a.audit(ctx, a.store, agentID, "container.start", container.ID, nil)
	return container, nil
}

func toolContainerStop(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ContainerID string `json:"containerId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	container, cerr := containerByID(ctx, a, args.ContainerID)
	if cerr != nil {
		return nil, cerr
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	_ = docker.Stop(ctx, container.DockerID) // stopping an already-stopped container is fine
	now := nowString()
	if err := a.store.UpdateContainerStatus(ctx, container.ID, shared.ContainerStopped, now); err != nil {
		return nil, internal(err)
	}
	container.Status = shared.ContainerStopped
	container.UpdatedAt = now
	a.audit(ctx, a.store, agentID, "container.stop", container.ID, nil)
	return container, nil
}

func toolContainerRemove(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ContainerID string `json:"containerId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	container, cerr := containerByID(ctx, a, args.ContainerID)
	if cerr != nil {
		return nil, cerr
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	_ = docker.Remove(ctx, container.DockerID)
	now := nowString()
	if err := a.store.UpdateContainerStatus(ctx, container.ID, shared.ContainerRemoved, now); err != nil {
		return nil, internal(err)
	}
	container.Status = shared.ContainerRemoved
	container.UpdatedAt = now
	a.audit(ctx, a.store, agentID, "container.remove", container.ID, nil)
	return container, nil
}

func toolContainerList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	list, err := a.store.ListContainers(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	if list == nil {
		list = []shared.Container{}
	}
	return map[string]any{"containers": list}, nil
}

// ----- async exec -----

func toolContainerExec(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ContainerID     string `json:"containerId"`
		Command         string `json:"command"`
		TimeoutMs       int    `json:"timeoutMs"`
		ClientRequestID string `json:"clientRequestId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Command) == "" {
		return nil, shared.BadArg("command is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	container, cerr := containerByID(ctx, a, args.ContainerID)
	if cerr != nil {
		return nil, cerr
	}
	if container.Status != shared.ContainerRunning {
		return nil, shared.Conflict("container is not running (status=" + container.Status + ")")
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	key := idemKey(agentID, "container_exec", args.ClientRequestID)
	if key != "" {
		if execID, ok := a.idemGet(key); ok {
			return map[string]any{"execId": execID, "status": shared.ExecRunning, "existing": true}, nil
		}
	}
	if !acquireAsync(a.execSem) {
		return nil, shared.NewError(shared.CodeAsyncBusy, "container exec concurrency limit reached").
			WithHint("wait for a running exec to finish, then retry")
	}
	timeout := time.Duration(args.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	exec := shared.ContainerExec{
		ID:          id.New("ex"),
		ContainerID: container.ID,
		AgentID:     agentID,
		Command:     args.Command,
		Status:      shared.ExecRunning,
		CreatedAt:   nowString(),
	}
	if err := a.store.CreateContainerExec(ctx, exec); err != nil {
		<-a.execSem
		return nil, internal(err)
	}
	if key != "" {
		a.idemSet(key, exec.ID)
	}
	go func() {
		defer func() { <-a.execSem }()
		execCtx, cancel := context.WithTimeout(a.backgroundCtx(), timeout)
		defer cancel()
		result, err := docker.Exec(execCtx, ports.DockerExecRequest{
			ContainerID: container.DockerID, Command: exec.Command, Timeout: timeout,
		})
		status := shared.ExecSucceeded
		errMsg := ""
		exitCode := result.ExitCode
		if err != nil {
			status = shared.ExecFailed
			errMsg = err.Error()
		} else if result.ExitCode != 0 {
			status = shared.ExecFailed
		}
		outputPath := a.writeAsyncLog("execs", exec.ID, result.Output)
		if uerr := a.store.UpdateContainerExec(context.Background(), exec.ID, status, &exitCode, outputPath, errMsg, nowString()); uerr != nil {
			a.log.Warn("update container exec failed", "execId", exec.ID, "error", uerr)
		}
	}()
	return map[string]any{
		"execId": exec.ID,
		"status": shared.ExecRunning,
		"hint":   "用 container_logs {containerId, execId} 查输出与状态",
	}, nil
}

func toolContainerLogs(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ContainerID string `json:"containerId"`
		ExecID      string `json:"execId"`
		Tail        int    `json:"tail"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	container, cerr := containerByID(ctx, a, args.ContainerID)
	if cerr != nil {
		return nil, cerr
	}
	docker, derr := a.requireDocker(ctx)
	if derr != nil {
		return nil, derr
	}
	if args.ExecID != "" {
		exec, found, err := a.store.GetContainerExec(ctx, args.ExecID)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.NotFound("container exec not found")
		}
		lines, truncated, err := readLogTail(exec.OutputPath, firstNonZero(args.Tail, 200))
		if err != nil {
			return nil, internal(err)
		}
		return map[string]any{
			"execId":     exec.ID,
			"status":     exec.Status,
			"exitCode":   exec.ExitCode,
			"error":      exec.Error,
			"outputPath": exec.OutputPath,
			"lines":      lines,
			"truncated":  truncated,
		}, nil
	}
	lines, err := docker.Logs(ctx, container.DockerID, firstNonZero(args.Tail, 200))
	if err != nil {
		return nil, shared.NewError(shared.CodeToolFailed, "docker logs failed: "+err.Error()).WithRetryable()
	}
	return map[string]any{"containerId": container.ID, "lines": lines}, nil
}

// readLogTail reads the last maxLines lines of an async log file.
func readLogTail(path string, maxLines int) ([]string, bool, error) {
	if path == "" {
		return []string{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, false, nil
		}
		return nil, false, err
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{}, false, nil
	}
	truncated := false
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
		truncated = true
	}
	return lines, truncated, nil
}

func firstNonZero(values ...int) int {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

// allocateContainerPorts resolves the requested port mappings against the
// project container_config.ports defaults and other live containers (B2).
// Accepted forms: "host:container", ":container"/"0:container" (ephemeral host),
// "containerPort" (ephemeral host). Host ports must be unique per project.
func (a *App) allocateContainerPorts(ctx context.Context, project shared.Project, requested []string) ([]string, error) {
	existing, err := a.store.ListContainers(ctx, project.ID)
	if err != nil {
		return nil, internal(err)
	}
	used := map[int]bool{}
	for _, ct := range existing {
		if ct.Status == shared.ContainerRemoved || len(ct.Ports) == 0 {
			continue
		}
		var mappings []string
		if json.Unmarshal(ct.Ports, &mappings) != nil {
			continue
		}
		for _, m := range mappings {
			parts := strings.Split(m, ":")
			if len(parts) >= 2 {
				if host, err := strconv.Atoi(parts[len(parts)-2]); err == nil && host > 0 {
					used[host] = true
				}
			}
		}
	}
	specs := append([]string{}, requested...)
	if len(specs) == 0 && project.ContainerConfig != "" {
		var cfg struct {
			Ports []string `json:"ports"`
		}
		if json.Unmarshal([]byte(project.ContainerConfig), &cfg) == nil {
			specs = cfg.Ports
		}
	}
	if len(specs) == 0 {
		specs = []string{":8080"}
	}
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		var host, containerPort int
		parts := strings.Split(spec, ":")
		switch {
		case len(parts) == 1:
			containerPort, err = strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil || containerPort <= 0 {
				return nil, shared.BadArg("invalid port mapping " + spec + " (want host:container or container)")
			}
		case len(parts) >= 2:
			containerPort, err = strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
			if err != nil || containerPort <= 0 {
				return nil, shared.BadArg("invalid port mapping " + spec + " (want host:container or container)")
			}
			if parsed, perr := strconv.Atoi(strings.TrimSpace(parts[len(parts)-2])); perr == nil {
				host = parsed
			}
		}
		if host > 0 {
			if used[host] {
				return nil, shared.Conflict("host port " + strconv.Itoa(host) + " is already used by another container in this project").
					WithHint("omit the host port (use \":container\") or pick a free port")
			}
			used[host] = true
			out = append(out, strconv.Itoa(host)+":"+strconv.Itoa(containerPort))
			continue
		}
		// Allocate an OS ephemeral host port.
		port, aerr := freeTCPPort()
		if aerr != nil {
			return nil, internal(aerr)
		}
		used[port] = true
		out = append(out, strconv.Itoa(port)+":"+strconv.Itoa(containerPort))
	}
	return out, nil
}

// freeTCPPort asks the OS for a free 127.0.0.1 TCP port.
func freeTCPPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// resolveRepoPath resolves a user-provided path against the project repo root;
// absolute paths are kept as-is and empty values fall back to defaults.
func resolveRepoPath(repoDir, userPath, defaultName string) string {
	p := strings.TrimSpace(userPath)
	if p == "" {
		p = defaultName
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(repoDir, p))
}
