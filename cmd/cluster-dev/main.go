package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	// Directories
	devDir       = ".dev"
	certsDir     = ".dev/certs"
	logsDir      = ".dev/logs"
	quillCoreBin = "./bin/quill-core"

	// Network ports
	quicBasePort   = 4433
	gossipBasePort = 7946

	// Timing
	bootstrapNodeDelay = 3 * time.Second
	regularNodeDelay   = 2 * time.Second
	shutdownTimeout    = 15 * time.Second
	cleanupTimeout     = 5 * time.Second

	// Validation limits
	minNodes = 1
	maxNodes = 100

	// Security
	gossipKeySize = 32

	// Files
	configFileMode = 0644

	// Config defaults
	defaultMaxIdleTimeout     = "30s"
	defaultMaxIncomingStreams = 1000
	defaultChallengeTTL       = "30s"
	defaultAuthTimeout        = "35s"
	defaultTimestampWindow    = "5s"
	defaultCleanupInterval    = "5s"
	defaultLogLevel           = "info"
	defaultLogFormat          = "text"
)

// NodeProcess представляет запущенную ноду.
type NodeProcess struct {
	cmd     *exec.Cmd
	nodeID  string
	logFile *os.File
	done    chan error // сигнал о завершении процесса
}

// NodeExit содержит информацию о завершившемся процессе.
type NodeExit struct {
	NodeID string
	Err    error
}

func main() {
	n := flag.Int("n", 3, "number of nodes")
	encrypt := flag.Bool("e", false, "enable gossip encryption")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	if *n < minNodes || *n > maxNodes {
		slog.Error("invalid number of nodes",
			slog.Int("n", *n),
			slog.Int("min", minNodes),
			slog.Int("max", maxNodes))
		os.Exit(1)
	}

	if err := checkPrerequisites(*n); err != nil {
		slog.Error("prerequisites check failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := os.MkdirAll(logsDir, 0755); err != nil {
		slog.Error("create logs dir failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	var gossipKey string
	if *encrypt {
		key, err := generateGossipKey()
		if err != nil {
			slog.Error("generate gossip key failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
		gossipKey = key
		fmt.Printf("\nGenerated gossip encryption key: %s\n\n", gossipKey)
	}

	configs, err := generateConfigs(*n, gossipKey)
	if err != nil {
		slog.Error("generate configs failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// Context для graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Ловим сигналы
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	// Канал для уведомления о падении ноды
	exitCh := make(chan NodeExit, *n)

	// Запускаем ноды
	processes, err := startNodes(ctx, *n, configs, exitCh)
	if err != nil {
		slog.Error("start nodes failed", slog.String("error", err.Error()))
		cleanupProcesses(processes)
		os.Exit(1)
	}

	// Cleanup при любом завершении
	defer cleanupProcesses(processes)

	fmt.Println("\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("✓ Cluster started successfully")
	fmt.Println()
	printClusterInfo(*n)
	fmt.Println()
	fmt.Printf("Logs: %s/node-*.log\n", logsDir)
	fmt.Printf("Configs: %s/node-*.yaml\n", devDir)
	fmt.Println()
	fmt.Println("Press Ctrl+C to stop cluster")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")

	// Ждём либо сигнала, либо падения ноды
	select {
	case sig := <-sigCh:
		fmt.Printf("\nReceived %v, shutting down cluster...\n", sig)
		shutdownNodes(processes)

	case exit := <-exitCh:
		fmt.Printf("\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
		fmt.Printf("✗ Node %s exited unexpectedly: %v\n\n", exit.NodeID, exit.Err)
		printNodeLog(exit.NodeID)
		fmt.Println("Stopping remaining nodes...")
		// Не делаем graceful shutdown — просто убиваем остальных
	}
}

func checkPrerequisites(n int) error {
	if _, err := os.Stat(quillCoreBin); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%s not found. Run 'make build' first", quillCoreBin)
		}
		return fmt.Errorf("stat %s: %w", quillCoreBin, err)
	}

	if _, err := os.Stat(certsDir); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("certificates not found. Run 'make certs-dev N=%d' first", n)
		}
		return fmt.Errorf("stat %s: %w", certsDir, err)
	}

	entries, err := os.ReadDir(certsDir)
	if err != nil {
		return fmt.Errorf("read certs dir: %w", err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("certs directory is empty. Run 'make certs-dev N=%d' first", n)
	}

	return nil
}

func generateGossipKey() (string, error) {
	key := make([]byte, gossipKeySize)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("read random: %w", err)
	}
	return hex.EncodeToString(key), nil
}

func generateConfigs(n int, gossipKey string) ([]string, error) {
	configs := make([]string, n)

	for i := 1; i <= n; i++ {
		quicPort := quicBasePort + i - 1
		gossipPort := gossipBasePort + i - 1
		configPath := filepath.Join(devDir, fmt.Sprintf("node-%d.yaml", i))

		seeds := ""
		if i > 1 {
			seeds = fmt.Sprintf("  - \"127.0.0.1:%d\"", gossipBasePort)
		}

		encryptionLine := ""
		if gossipKey != "" {
			encryptionLine = fmt.Sprintf("  encryption_key: \"%s\"", gossipKey)
		}

		config := fmt.Sprintf(`server:
  host: "127.0.0.1"
  port: %d
  quic:
    max_idle_timeout: %s
    max_incoming_streams: %d

cluster:
  bind_addr: "127.0.0.1"
  bind_port: %d
  advertise_addr: "127.0.0.1"
  advertise_port: %d
  seeds:
%s
%s

tls:
  cert_file: "%s/node-%d.crt"
  key_file: "%s/node-%d.key"
  ca_file: "%s/cluster-ca.crt"

auth:
  challenge_ttl: %s
  auth_timeout: %s
  timestamp_window: %s
  cleanup_interval: %s

log:
  level: "%s"
  format: "%s"
`,
			quicPort,
			defaultMaxIdleTimeout,
			defaultMaxIncomingStreams,
			gossipPort,
			gossipPort,
			seeds,
			encryptionLine,
			certsDir, i,
			certsDir, i,
			certsDir,
			defaultChallengeTTL,
			defaultAuthTimeout,
			defaultTimestampWindow,
			defaultCleanupInterval,
			defaultLogLevel,
			defaultLogFormat)

		if err := os.WriteFile(configPath, []byte(config), configFileMode); err != nil {
			return nil, fmt.Errorf("write config %s: %w", configPath, err)
		}

		configs[i-1] = configPath
	}

	return configs, nil
}

// startNode запускает ноду и возвращает процесс.
// Запускает горутину для мониторинга завершения.
func startNode(nodeNum int, configPath string, exitCh chan<- NodeExit) (*NodeProcess, error) {
	nodeID := fmt.Sprintf("node-%d", nodeNum)
	logPath := filepath.Join(logsDir, fmt.Sprintf("%s.log", nodeID))

	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, fmt.Errorf("create log file: %w", err)
	}

	cmd := exec.Command(quillCoreBin, "-config", configPath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start %s: %w", nodeID, err)
	}

	proc := &NodeProcess{
		cmd:     cmd,
		nodeID:  nodeID,
		logFile: logFile,
		done:    make(chan error, 1),
	}

	// Мониторим процесс в горутине
	go func() {
		err := cmd.Wait()
		proc.done <- err
		// Сигналим в общий канал о падении
		exitCh <- NodeExit{NodeID: nodeID, Err: err}
	}()

	quicPort := quicBasePort + nodeNum - 1
	gossipPort := gossipBasePort + nodeNum - 1

	fmt.Printf("Started %s (PID %d)\n", nodeID, cmd.Process.Pid)
	fmt.Printf("  QUIC:   127.0.0.1:%d\n", quicPort)
	fmt.Printf("  Gossip: 127.0.0.1:%d\n", gossipPort)
	fmt.Printf("  Log:    %s\n\n", logPath)

	return proc, nil
}

// startNodes запускает все ноды с задержками между ними.
// Если какая-то нода падает во время старта других — сразу возвращает ошибку.
func startNodes(ctx context.Context, n int, configs []string, exitCh chan NodeExit) ([]*NodeProcess, error) {
	processes := make([]*NodeProcess, 0, n)

	fmt.Printf("Starting %d node cluster...\n\n", n)

	for i := range n {
		proc, err := startNode(i+1, configs[i], exitCh)
		if err != nil {
			return processes, err
		}
		processes = append(processes, proc)

		// Определяем задержку
		delay := regularNodeDelay
		if i == 0 {
			delay = bootstrapNodeDelay
		}

		// Ждём задержку, но проверяем не упала ли какая-то нода
		select {
		case <-ctx.Done():
			return processes, ctx.Err()

		case exit := <-exitCh:
			// Нода упала во время старта
			fmt.Printf("\n✗ Node %s failed during startup: %v\n\n", exit.NodeID, exit.Err)
			printNodeLog(exit.NodeID)
			return processes, fmt.Errorf("node %s exited during startup", exit.NodeID)

		case <-time.After(delay):
			// OK, продолжаем
		}
	}

	return processes, nil
}

func shutdownNodes(processes []*NodeProcess) {
	// Отправляем SIGTERM
	for _, p := range processes {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
		}
	}

	// Ждём завершения с таймаутом
	var wg sync.WaitGroup
	done := make(chan struct{})

	for _, p := range processes {
		wg.Add(1)
		go func(proc *NodeProcess) {
			defer wg.Done()
			select {
			case <-proc.done:
			case <-time.After(shutdownTimeout):
			}
		}(p)
	}

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		fmt.Println("✓ All nodes stopped gracefully")
	case <-time.After(shutdownTimeout):
		fmt.Println("⚠ Shutdown timeout, killing processes...")
		for _, p := range processes {
			if p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
		}
		<-done
	}
}

func cleanupProcesses(processes []*NodeProcess) {
	for _, p := range processes {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
		}
	}

	// Ждём немного
	time.Sleep(500 * time.Millisecond)

	// Убиваем если ещё живы
	for _, p := range processes {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	}

	// Закрываем лог файлы
	for _, p := range processes {
		if p.logFile != nil {
			p.logFile.Close()
		}
	}
}

func printClusterInfo(n int) {
	fmt.Println("Cluster Info:")
	fmt.Printf("%-10s %-25s %-25s\n", "Node", "QUIC Address", "Gossip Address")
	for i := 1; i <= n; i++ {
		quicPort := quicBasePort + i - 1
		gossipPort := gossipBasePort + i - 1
		fmt.Printf("%-10s %-25s %-25s\n",
			fmt.Sprintf("node-%d", i),
			fmt.Sprintf("127.0.0.1:%d", quicPort),
			fmt.Sprintf("127.0.0.1:%d", gossipPort))
	}
}

// printNodeLog выводит последние строки лога упавшей ноды.
func printNodeLog(nodeID string) {
	logPath := filepath.Join(logsDir, fmt.Sprintf("%s.log", nodeID))

	content, err := os.ReadFile(logPath)
	if err != nil {
		fmt.Printf("(failed to read log: %v)\n", err)
		return
	}

	fmt.Printf("=== %s log ===\n", nodeID)

	lines := splitLines(string(content))
	start := 0
	if len(lines) > 30 {
		start = len(lines) - 30
	}
	for _, line := range lines[start:] {
		fmt.Printf("  %s\n", line)
	}
	fmt.Println()
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := range len(s) {
		if s[i] == '\n' {
			line := s[start:i]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			lines = append(lines, line)
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}
