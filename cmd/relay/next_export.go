package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"relay.local/relay/services/statichost"
)

var (
	errBuildTool    = errors.New("buildToolMissing")
	errBuildInstall = errors.New("buildInstallFailed")
	errStaticBuild  = errors.New("staticBuildFailed")
	errNextServer   = errors.New("nextNeedsServer")
	errNextSecurity = errors.New("nextSecurityUpdate")
)

var nextConfigNames = []string{"next.config.js", "next.config.mjs", "next.config.ts", "next.config.mts", "next.config.cjs"}

func buildNextExport(ctx context.Context, plan compatibilityPlan, manager string) (string, func(), error) {
	dir, cleanup, err := stageNextProject(ctx, plan.Directory)
	if err != nil {
		return "", cleanup, err
	}
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()

	if err := configureNextExport(dir); err != nil {
		return "", cleanup, errStaticBuild
	}
	if err := installNextDependencies(ctx, os.Stderr, dir, manager, plan.Manager); err != nil {
		return "", cleanup, err
	}
	log := &nextExportLog{}
	if err := previewProcess(ctx, io.MultiWriter(os.Stderr, log), dir, manager, "run", plan.Script); err != nil {
		if log.securityUpdate {
			return "", cleanup, errNextSecurity
		}
		if log.requiresServer {
			return "", cleanup, errNextServer
		}
		return "", cleanup, errStaticBuild
	}
	output := filepath.Join(dir, "out")
	if err := statichost.Pack(ctx, output, io.Discard); err != nil {
		return "", cleanup, err
	}
	success = true
	return output, cleanup, nil
}

func stageNextProject(ctx context.Context, source string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "relay-next-*")
	if err != nil {
		return "", func() {}, errStaticBuild
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := copyNextProject(ctx, source, dir); err != nil {
		cleanup()
		return "", func() {}, errStaticBuild
	}
	return dir, cleanup, nil
}

func installNextDependencies(ctx context.Context, logs io.Writer, dir, executable, manager string) error {
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "next", "package.json")); err == nil {
		return nil
	}
	if err := previewProcess(ctx, logs, dir, executable, dependencyInstall(dir, manager)...); err != nil {
		return errBuildInstall
	}
	return nil
}

func dependencyInstall(dir, manager string) []string {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch manager {
	case "npm":
		if has("package-lock.json") || has("npm-shrinkwrap.json") {
			return []string{"ci", "--include=dev"}
		}
		return []string{"install", "--include=dev"}
	case "pnpm":
		if has("pnpm-lock.yaml") {
			return []string{"install", "--frozen-lockfile"}
		}
	case "yarn":
		if has("yarn.lock") {
			return []string{"install", "--frozen-lockfile"}
		}
	case "bun":
		if has("bun.lock") || has("bun.lockb") {
			return []string{"install", "--frozen-lockfile"}
		}
	}
	return []string{"install"}
}

// Keep the build isolated from the selected project, including its dependency
// tree. Relative links inside the copy support both npm and pnpm layouts.
func copyNextProject(ctx context.Context, source, destination string) error {
	skipNodeModules := false
	isNodeModules := func(rel string) bool {
		return rel == "node_modules" || strings.HasPrefix(rel, "node_modules"+string(os.PathSeparator))
	}
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil || rel == "." {
			return err
		}
		if skipNodeModules && isNodeModules(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		switch rel {
		case ".git", ".next", "out", ".vercel", ".turbo":
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(destination, rel)
		if entry.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(link) {
				link = filepath.Join(filepath.Dir(path), link)
			}
			local, err := filepath.Rel(source, link)
			if err != nil || !filepath.IsLocal(local) {
				return errors.New("project link points outside the selected folder")
			}
			link, err = filepath.Rel(filepath.Dir(target), filepath.Join(destination, local))
			if err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil {
				if isNodeModules(rel) {
					skipNodeModules = true
					_ = os.RemoveAll(filepath.Join(destination, "node_modules"))
					return nil
				}
				return err
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		return copyBuildFile(path, target, info.Mode())
	})
}

func copyBuildFile(source, target string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|mode&0100)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func configureNextExport(dir string) error {
	wrapper := "next.config.mjs"
	importConfig := "const original = {};\n"
	parameters := "phase, context"
	configType := ""
	configCast := ""
	for _, name := range nextConfigNames {
		config := filepath.Join(dir, name)
		info, err := os.Lstat(config)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("Next.js config must be a regular file")
		}
		original := "relay-original-" + name
		if _, err := os.Lstat(filepath.Join(dir, original)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("Next.js config filename conflict")
		}
		if err := os.Rename(config, filepath.Join(dir, original)); err != nil {
			return err
		}
		switch filepath.Ext(name) {
		case ".ts":
			wrapper = name
			original = strings.TrimSuffix(original, ".ts")
			parameters = "phase: string, context: { defaultConfig: import('next').NextConfig }"
			configType = ": import('next').NextConfig | undefined"
			configCast = " as import('next').NextConfig | undefined"
		case ".mts":
			wrapper = name
			parameters = "phase: string, context: { defaultConfig: import('next').NextConfig }"
			configType = ": import('next').NextConfig | undefined"
			configCast = " as import('next').NextConfig | undefined"
		}
		importConfig = fmt.Sprintf("import original from %q;\n", "./"+original)
		break
	}

	config := importConfig + "export default async function relayExport(" + parameters + ") {\n" +
		"  const config" + configType + " = (typeof original === \"function\"\n" +
		"    ? await Reflect.apply(original, undefined, [phase, context])\n" +
		"    : original)" + configCast + ";\n" + `
  if (config?.output !== "export" &&
      (config?.rewrites || config?.redirects || config?.headers || config?.i18n)) {
    throw new Error("RELAY_NEXT_REQUIRES_SERVER");
  }
  return {
    ...config,
    output: "export",
    distDir: ".next",
    images: {
      ...config?.images,
      unoptimized: config?.images?.unoptimized ?? (!config?.images?.loader || config.images.loader === "default"),
    },
  };
}
`
	file, err := os.OpenFile(filepath.Join(dir, wrapper), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, config)
	return errors.Join(err, file.Close())
}

type nextExportLog struct {
	securityUpdate bool
	requiresServer bool
	tail           []byte
}

func (l *nextExportLog) Write(p []byte) (int, error) {
	if !l.requiresServer || !l.securityUpdate {
		l.tail = append(l.tail, p...)
		if bytes.Contains(l.tail, []byte("SecurityFatalError]: Your version of Next.js")) {
			l.securityUpdate = true
		}
		for _, marker := range []string{
			"is missing \"generateStaticParams()\"",
			"getServerSideProps cannot be used with",
			"getServerSideProps can not be used with",
			"are not supported with static export",
			"Dynamic server usage",
			"couldn't be rendered statically because it used",
			"RELAY_NEXT_REQUIRES_SERVER",
			"cannot be exported when using",
		} {
			if bytes.Contains(l.tail, []byte(marker)) {
				l.requiresServer = true
				break
			}
		}
		const limit = 256
		if len(l.tail) > limit {
			l.tail = append(l.tail[:0], l.tail[len(l.tail)-limit:]...)
		}
	}
	return len(p), nil
}
