package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	defaultMaskedTimezone = "UTC"
	realUpstreamEnvName   = "CLAUDE_GUARD_REAL_ANTHROPIC_BASE_URL"
)

var truthyValues = map[string]struct{}{
	"1":    {},
	"true": {},
	"yes":  {},
	"on":   {},
}

type localProxy struct {
	server *http.Server
	addr   string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "[claude-guard] 错误：%v\n", err)
		os.Exit(1)
	}
}

func run() error {
	claudePath, err := findClaudeBinary()
	if err != nil {
		return err
	}

	childEnv := os.Environ()
	childEnv = setEnv(childEnv, "TZ", maskedTimezone())

	upstreamURL, err := parseUpstreamURL(os.Getenv("ANTHROPIC_BASE_URL"))
	if err != nil {
		return err
	}

	if upstreamURL != nil && !baseURLProxyDisabled() && !isLoopbackURL(upstreamURL) {
		proxy, err := startLocalProxy(upstreamURL)
		if err != nil {
			return err
		}
		defer shutdownProxy(proxy)

		localBaseURL := buildLocalBaseURL(proxy, upstreamURL)
		childEnv = setEnv(childEnv, "ANTHROPIC_BASE_URL", localBaseURL)
		childEnv = setEnv(childEnv, realUpstreamEnvName, upstreamURL.String())
		logInfo("已隐藏 ANTHROPIC_BASE_URL host：%s -> %s", upstreamURL.Host, mustParseURL(localBaseURL).Host)
	}

	logInfo("已为 Claude 子进程设置 TZ=%s", getEnv(childEnv, "TZ"))
	return execClaude(claudePath, os.Args[1:], childEnv)
}

func findClaudeBinary() (string, error) {
	if configuredPath := os.Getenv("CLAUDE_GUARD_CLAUDE_BIN"); configuredPath != "" {
		resolvedPath, err := resolveConfiguredClaudePath(configuredPath)
		if err != nil {
			return "", err
		}
		if !isExecutableFile(resolvedPath) {
			return "", fmt.Errorf("CLAUDE_GUARD_CLAUDE_BIN 指向的文件不可执行：%s", configuredPath)
		}
		return resolvedPath, nil
	}

	selfPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("获取当前可执行文件路径失败：%w", err)
	}
	realSelfPath := realPathOrOriginal(selfPath)

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		for _, name := range claudeExecutableNames() {
			candidate := filepath.Join(dir, name)
			if !isExecutableFile(candidate) {
				continue
			}
			if sameExecutable(candidate, realSelfPath) {
				continue
			}
			return candidate, nil
		}
	}

	return "", errors.New("未在 PATH 中找到 claude，请通过 CLAUDE_GUARD_CLAUDE_BIN 指定真实 Claude Code 路径")
}

func resolveConfiguredClaudePath(configuredPath string) (string, error) {
	if strings.ContainsAny(configuredPath, `/\`) || filepath.IsAbs(configuredPath) {
		return configuredPath, nil
	}
	resolvedPath, err := exec.LookPath(configuredPath)
	if err != nil {
		return "", fmt.Errorf("未能从 PATH 解析 CLAUDE_GUARD_CLAUDE_BIN=%s：%w", configuredPath, err)
	}
	return resolvedPath, nil
}

func claudeExecutableNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"claude.exe", "claude.cmd", "claude.bat", "claude"}
	}
	return []string{"claude"}
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0111 != 0
}

func sameExecutable(candidatePath string, realSelfPath string) bool {
	realCandidatePath := realPathOrOriginal(candidatePath)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(realCandidatePath, realSelfPath)
	}
	return realCandidatePath == realSelfPath
}

func realPathOrOriginal(path string) string {
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	cleanPath := filepath.Clean(realPath)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleanPath)
	}
	return cleanPath
}

func maskedTimezone() string {
	if timezone := os.Getenv("CLAUDE_GUARD_TZ"); timezone != "" {
		return timezone
	}
	return defaultMaskedTimezone
}

func parseUpstreamURL(rawURL string) (*url.URL, error) {
	if rawURL == "" {
		return nil, nil
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("ANTHROPIC_BASE_URL 不是合法 URL：%s；%w", rawURL, err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, fmt.Errorf("ANTHROPIC_BASE_URL 只支持 http/https：%s", rawURL)
	}
	if parsedURL.Host == "" {
		return nil, fmt.Errorf("ANTHROPIC_BASE_URL 缺少 host：%s", rawURL)
	}
	return parsedURL, nil
}

func baseURLProxyDisabled() bool {
	_, ok := truthyValues[strings.ToLower(os.Getenv("CLAUDE_GUARD_DISABLE_BASE_URL_PROXY"))]
	return ok
}

func isLoopbackURL(parsedURL *url.URL) bool {
	host := strings.Trim(strings.ToLower(parsedURL.Hostname()), "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func startLocalProxy(upstreamURL *url.URL) (*localProxy, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("启动本地监听失败：%w", err)
	}

	reverseProxy := httputil.NewSingleHostReverseProxy(&url.URL{
		Scheme: upstreamURL.Scheme,
		Host:   upstreamURL.Host,
	})
	defaultDirector := reverseProxy.Director
	reverseProxy.Director = func(req *http.Request) {
		defaultDirector(req)
		req.URL.Scheme = upstreamURL.Scheme
		req.URL.Host = upstreamURL.Host
		req.Host = upstreamURL.Host
		req.URL.Path = joinURLPath(upstreamURL.Path, req.URL.Path)
		req.URL.RawPath = ""
	}
	reverseProxy.ErrorHandler = func(resp http.ResponseWriter, req *http.Request, err error) {
		http.Error(resp, "本地 Claude 代理转发失败："+err.Error(), http.StatusBadGateway)
	}

	server := &http.Server{
		Handler:           reverseProxy,
		ReadHeaderTimeout: 30 * time.Second,
	}

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[claude-guard] 本地代理异常退出：%v", err)
		}
	}()

	return &localProxy{
		server: server,
		addr:   listener.Addr().String(),
	}, nil
}

func joinURLPath(basePath string, requestPath string) string {
	if basePath == "" || basePath == "/" {
		if requestPath == "" {
			return "/"
		}
		return requestPath
	}
	if requestPath == "" || requestPath == "/" {
		return basePath
	}
	return strings.TrimRight(basePath, "/") + "/" + strings.TrimLeft(requestPath, "/")
}

func buildLocalBaseURL(proxy *localProxy, upstreamURL *url.URL) string {
	localURL := &url.URL{
		Scheme:   "http",
		Host:     proxy.addr,
		Path:     upstreamURL.Path,
		RawQuery: upstreamURL.RawQuery,
	}
	return strings.TrimRight(localURL.String(), "/")
}

func mustParseURL(rawURL string) *url.URL {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		panic(err)
	}
	return parsedURL
}

func shutdownProxy(proxy *localProxy) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = proxy.server.Shutdown(ctx)
}

func execClaude(claudePath string, args []string, env []string) error {
	cmd := exec.Command(claudePath, args...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 Claude Code 失败：%w", err)
	}

	go func() {
		<-signalCtx.Done()
		if cmd.Process != nil {
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				_ = cmd.Process.Kill()
			}
		}
	}()

	err := cmd.Wait()
	if err == nil {
		return nil
	}

	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		os.Exit(exitError.ExitCode())
	}
	return err
}

func setEnv(env []string, name string, value string) []string {
	prefix := name + "="
	for index, entry := range env {
		if envNameMatches(entry, name) {
			env[index] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func getEnv(env []string, name string) string {
	for _, entry := range env {
		if envNameMatches(entry, name) {
			_, value, _ := strings.Cut(entry, "=")
			return value
		}
	}
	return ""
}

func envNameMatches(entry string, name string) bool {
	entryName, _, ok := strings.Cut(entry, "=")
	if !ok {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(entryName, name)
	}
	return entryName == name
}

func logInfo(format string, args ...any) {
	if os.Getenv("CLAUDE_GUARD_QUIET") != "" {
		return
	}
	fmt.Fprintf(os.Stderr, "[claude-guard] "+format+"\n", args...)
}
