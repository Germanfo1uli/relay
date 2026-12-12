package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"relay.local/relay/services/statichost"
)

type previewPlan struct {
	Directory   string `json:"directory"`
	Output      string `json:"output,omitempty"`
	Manager     string `json:"manager"`
	Framework   string `json:"framework"`
	BuildScript string `json:"buildScript"`
	StartScript string `json:"startScript,omitempty"`
	Digest      string `json:"digest"`
}

func planPreview(ctx context.Context, dir string) (previewPlan, error) {
	absolute, info, data, err := readProject(dir)
	if errors.Is(err, os.ErrNotExist) {
		static, inspectErr := inspectProject(ctx, dir)
		if inspectErr != nil {
			return previewPlan{}, inspectErr
		}
		if static.Output != "" {
			return previewPlan{Directory: static.Directory, Output: static.Output, Framework: "html",
				Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("html\x00"+static.Output)))}, nil
		}
	}
	if err != nil {
		return previewPlan{}, err
	}
	if info.Scripts["build"] == "" {
		return previewPlan{}, errors.New("package.json has no build script")
	}
	plan := previewPlan{Directory: absolute, BuildScript: info.Scripts["build"], StartScript: info.Scripts["start"]}
	for _, framework := range []string{"next", "vite"} {
		if info.Dependencies[framework] != "" || info.DevDependencies[framework] != "" {
			plan.Framework = framework
			break
		}
	}
	switch plan.Framework {
	case "next":
	case "vite":
		if info.Dependencies["@sveltejs/kit"] != "" || info.DevDependencies["@sveltejs/kit"] != "" ||
			info.Dependencies["nuxt"] != "" || info.DevDependencies["nuxt"] != "" ||
			info.Dependencies["astro"] != "" || info.DevDependencies["astro"] != "" {
			return previewPlan{}, errors.New("use Live Hosting for this framework; its Vite output may need a server adapter")
		}
	default:
		return previewPlan{}, errors.New("Optimized Preview currently supports Next.js and static Vite")
	}
	plan.Manager, err = packageManager(absolute, info.PackageManager)
	if err != nil {
		return previewPlan{}, err
	}
	hash := sha256.New()
	_, _ = hash.Write(data)
	_, _ = io.WriteString(hash, "\x00"+plan.Manager+"\x00"+absolute)
	if plan.Framework == "next" {
		if root, err := os.OpenRoot(absolute); err == nil {
			defer root.Close()
			for _, name := range nextConfigNames {
				if config, err := readProjectFile(root, name); err == nil {
					_, _ = io.WriteString(hash, "\x00"+name+"\x00")
					_, _ = hash.Write(config)
				}
			}
		}
	}
	plan.Digest = fmt.Sprintf("%x", hash.Sum(nil))
	return plan, nil
}

func previewCLI(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("preview", flag.ContinueOnError)
	dir := flags.String("dir", "", "Next.js or Vite project directory")
	allow := flags.Bool("allow-scripts", false, "authorize the displayed project commands")
	port := flags.Int("port", 0, "preview port; choose a free port by default")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("use relay preview --dir PROJECT")
	}
	plan, err := planPreview(ctx, *dir)
	if err != nil {
		return err
	}
	fmt.Printf("Working directory: %s\n", plan.Directory)
	if plan.BuildScript != "" {
		fmt.Printf("Build: %s run build\n", plan.Manager)
	}
	if plan.Framework == "html" {
		fmt.Printf("Serve: %s via Relay on 127.0.0.1\n", plan.Output)
	} else if plan.Framework == "next" {
		fmt.Printf("Serve: out/ if exported, otherwise %s run start (127.0.0.1)\n", plan.Manager)
	} else {
		fmt.Println("Serve: dist/ via Relay on 127.0.0.1")
	}
	if !*allow {
		return nil
	}
	return runPreview(ctx, plan, *port, os.Stdout, func(phase string, port int) {
		if phase == "ready" || phase == "ready-export" {
			if phase == "ready-export" {
				fmt.Println("Using existing out/ export")
			}
			fmt.Printf("Listening on http://127.0.0.1:%d — use Local Sites to publish\n", port)
		}
	})
}

func runPreview(ctx context.Context, plan previewPlan, port int, logs io.Writer, report func(string, int)) error {
	if port != 0 && (port < 1024 || port > 65535) {
		return errors.New("preview port must be 0 or between 1024 and 65535")
	}
	if plan.Framework == "html" {
		root, err := os.OpenRoot(plan.Output)
		if err != nil {
			return err
		}
		defer root.Close()
		return serveLocalExport(ctx, port, root, report)
	}
	manager, err := exec.LookPath(plan.Manager)
	if err != nil {
		return errBuildTool
	}
	report("building", 0)
	build, stopBuild := context.WithTimeout(ctx, 15*time.Minute)
	defer stopBuild()
	directory := plan.Directory
	if plan.Framework == "next" {
		workDir, cleanup, err := stageNextProject(build, directory)
		if err != nil {
			return err
		}
		defer cleanup()
		directory = workDir
		if err := installNextDependencies(build, logs, directory, manager, plan.Manager); err != nil {
			return err
		}
	} else if _, err := os.Stat(filepath.Join(directory, "node_modules")); err != nil {
		if _, pnpErr := os.Stat(filepath.Join(directory, ".pnp.cjs")); pnpErr != nil {
			return errors.New("project dependencies are missing; install them with the selected package manager")
		}
	}
	nextLog := &nextExportLog{}
	buildLogs := logs
	if plan.Framework == "next" {
		buildLogs = io.MultiWriter(logs, nextLog)
	}
	if err := previewProcess(build, buildLogs, directory, manager, "run", "build"); err != nil {
		if nextLog.securityUpdate {
			root, exportErr := openNextPreviewExport(plan.Directory)
			if exportErr != nil {
				return errNextSecurity
			}
			defer root.Close()
			return serveLocalExport(ctx, port, root, func(_ string, port int) {
				report("ready-export", port)
			})
		}
		return fmt.Errorf("build failed: %w", err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	address := listener.Addr().String()
	if plan.Framework == "next" {
		if exportRoot, err := openNextPreviewExport(directory); err == nil {
			defer exportRoot.Close()
			return servePreview(ctx, listener, statichost.ExportHandler(exportRoot), report)
		}
		if plan.StartScript == "" {
			return errors.New("Next.js build did not export HTML and has no production start script")
		}
		listener.Close()
		_, chosen, _ := net.SplitHostPort(address)
		start := []string{"run", "start"}
		if plan.Manager == "npm" {
			start = append(start, "--")
		}
		start = append(start, "--hostname", "127.0.0.1", "--port", chosen)
		ready, stopReady := context.WithCancel(ctx)
		defer stopReady()
		report("starting", 0)
		go waitPreview(ready, address, report)
		return previewProcess(ctx, logs, directory, manager, start...)
	}
	root, err := os.OpenRoot(filepath.Join(plan.Directory, "dist"))
	if err != nil {
		return errors.New("the Vite build did not produce dist/")
	}
	defer root.Close()
	if index, err := root.Stat("index.html"); err != nil || !index.Mode().IsRegular() {
		return errors.New("dist/ must contain a static index.html")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		for _, component := range strings.Split(name, "/") {
			if strings.HasPrefix(component, ".") || component == "node_modules" {
				http.NotFound(w, r)
				return
			}
		}
		info, err := root.Stat(name)
		if err != nil && filepath.Ext(name) == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
			name = "index.html"
			info, err = root.Stat(name)
		}
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFileFS(w, r, root.FS(), name)
	})
	return servePreview(ctx, listener, handler, report)
}

func openNextPreviewExport(directory string) (*os.Root, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat("out")
	if err != nil || !info.IsDir() {
		return nil, errors.New("no Next.js export")
	}
	output, err := root.OpenRoot("out")
	if err != nil {
		return nil, err
	}
	info, err = output.Lstat("index.html")
	if err != nil || !info.Mode().IsRegular() {
		_ = output.Close()
		return nil, errors.New("no Next.js index")
	}
	return output, nil
}

func serveLocalExport(ctx context.Context, port int, root *os.Root, report func(string, int)) error {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	return servePreview(ctx, listener, statichost.ExportHandler(root), report)
}

func servePreview(ctx context.Context, listener net.Listener, handler http.Handler, report func(string, int)) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	report("ready", listener.Addr().(*net.TCPAddr).Port)
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func previewProcess(ctx context.Context, logs io.Writer, dir, executable string, args ...string) error {
	process, err := previewCommand(ctx, executable, args)
	if err != nil {
		return err
	}
	process.Dir = dir
	process.Env = append(os.Environ(), "NEXT_TELEMETRY_DISABLED=1")
	process.Stdout, process.Stderr = logs, logs
	process.WaitDelay = 4 * time.Second
	return runPreviewProcess(ctx, process)
}

func waitPreview(ctx context.Context, address string, report func(string, int)) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	timer := time.NewTicker(400 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
		if err != nil {
			return
		}
		resp, err := client.Do(request)
		if err == nil {
			resp.Body.Close()
			_, port, _ := net.SplitHostPort(address)
			value, _ := strconv.Atoi(port)
			report("ready", value)
			return
		}
	}
}
