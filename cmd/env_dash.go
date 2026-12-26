package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"efctl/pkg/config"
	"efctl/pkg/container"
	"efctl/pkg/dashboard"
	"efctl/pkg/env"
	"efctl/pkg/setup"
	"efctl/pkg/status"
	"efctl/pkg/sui"
	"efctl/pkg/ui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
)

var envDashCmd = &cobra.Command{
	Use:   "dash",
	Short: "Launch the environment dashboard",
	Long:  `Launches an interactive, responsive terminal dashboard for the EVE Frontier local development environment.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		res := env.CheckPrerequisites()
		engine, _ := res.Engine()
		if engine == "" {
			engine = "docker" // Default fallback if not found
		}

		m := initialModel(engine, workspacePath)

		// Only enable debug logging when explicitly requested;
		// log to a user-owned directory with restrictive permissions.
		if debugMode, _ := cmd.Flags().GetBool("debug"); debugMode {
			homeDir, err := os.UserHomeDir()
			if err == nil {
				logDir := filepath.Join(homeDir, ".efctl")
				_ = os.MkdirAll(logDir, 0700)
				logPath := filepath.Join(logDir, "dash-debug.log")
				f, fErr := tea.LogToFile(logPath, "debug")
				if fErr == nil {
					defer f.Close()
					// Restrict file permissions to owner-only
					_ = os.Chmod(logPath, 0600)
				}
			}
		}

		p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())

		// Start log collection
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go collectLogs(ctx, p, m.engine, workspacePath)

		if _, err := p.Run(); err != nil {
			return err
		}
		return nil
	},
}

func init() {
	envDashCmd.Flags().Bool("debug", false, "Enable debug logging to ~/.efctl/dash-debug.log")
	envCmd.AddCommand(envDashCmd)
}

// styling
var (
	cyan   = lipgloss.Color("#00FFFF")
	orange = lipgloss.Color("#FF7400")
	dark   = lipgloss.Color("#111111")
	white  = lipgloss.Color("#FFFFFF")
	gray   = lipgloss.Color("#666666")
	red    = lipgloss.Color("#FF4444")
	green  = lipgloss.Color("#00CC66")
	yellow = lipgloss.Color("#FFAA00")

	headerStyle = lipgloss.NewStyle().
			Foreground(dark).
			Background(orange). // Approximate for gradient
			Padding(0, 1).
			Bold(true)

	labelStyle = lipgloss.NewStyle().Foreground(orange).Bold(true)
	valueStyle = lipgloss.NewStyle().Foreground(cyan)
	grayStyle  = lipgloss.NewStyle().Foreground(gray)
)

type containerStat struct {
	Name   string
	Status string
	CPU    string
	Mem    string
}

type recentTx struct {
	Digest  string
	Status  string
	Kind    string
	Age     string
	Sender  string
	GasUsed string
}

type chainStat struct {
	Checkpoint string
	Epoch      string
	TxCount    string
	RecentTxs  []recentTx
}

type worldEvent struct {
	EventType  string
	Module     string
	Sender     string
	Age        string
	ParsedJSON map[string]interface{}
}

type TickMsg time.Time
type LogMsg string

// restartUpMsg is sent after a successful env down to chain into env up during restart.
type restartUpMsg struct {
	upCmd *exec.Cmd
}

type StatsMsg struct {
	Sui            containerStat
	Pg             containerStat
	Fe             containerStat
	Chain          chainStat
	Objects        []string
	Admin          string
	EnvVars        map[string]string
	WorldObjs      map[string]string // component → object ID from extracted-object-ids.json
	Addresses      map[string]string // role → address (Admin, Player A, Player B, Sponsor)
	WorldPkgID     string
	DiscoveredPkgs []statPackage
	Events         []worldEvent
	Assemblies     []statAssembly
	Extensions     []statExtension
}

type statPackage struct {
	ID      string
	Version string
	Owner   string
}

type statAssembly struct {
	Name string
	ID   string
	Type string
}

type statExtension struct {
	Name string
	ID   string
	Type string
}

func tickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

// extractAdmin extracts ADMIN_ADDRESS from the .env file
func extractAdmin(workspace string) string {
	envPath := filepath.Join(workspace, "world-contracts", ".env")
	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		envPath = filepath.Join(workspace, "test-env", "world-contracts", ".env")
	}
	data, err := os.ReadFile(envPath) // #nosec G304 -- path constructed from known workspace prefix
	if err != nil {
		return "Unknown"
	}
	re := regexp.MustCompile(`(?m)^ADMIN_ADDRESS=(0x[a-fA-F0-9]+)`)
	matches := re.FindStringSubmatch(string(data))
	if len(matches) > 1 {
		return matches[1]
	}
	// Fallback to derive from private key
	reKey := regexp.MustCompile(`(?m)^ADMIN_PRIVATE_KEY=(suiprivkey[a-z0-9]+)`)
	keyMatches := reKey.FindStringSubmatch(string(data))
	if len(keyMatches) > 1 {
		if addr, err := sui.DeriveAddressFromPrivateKey(keyMatches[1]); err == nil {
			return addr
		}
	}
	return "Not Found"
}

// extractEnvVars reads key=value pairs from the world-contracts .env file.
func extractEnvVars(workspace string) map[string]string {
	result := make(map[string]string)
	envPath := filepath.Join(workspace, "world-contracts", ".env")
	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		envPath = filepath.Join(workspace, "test-env", "world-contracts", ".env")
	}
	data, err := os.ReadFile(envPath) // #nosec G304 -- path constructed from known workspace prefix
	if err != nil {
		return result
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 && parts[1] != "" {
			result[parts[0]] = parts[1]
		}
	}
	return result
}

// formatAge delegates to the dashboard package.
func formatAge(d time.Duration) string {
	return dashboard.FormatAge(d)
}

// renderStatus delegates to the dashboard package.
func renderStatus(s string) string {
	return dashboard.RenderStatus(s)
}

// formatWithCommas delegates to the dashboard package.
func formatWithCommas(s string) string {
	return dashboard.FormatWithCommas(s)
}

// shortKind delegates to the dashboard package.
func shortKind(kind string) string {
	return dashboard.ShortKind(kind)
}

// formatGas delegates to the dashboard package.
func formatGas(computation, storage, rebate string) string {
	return dashboard.FormatGas(computation, storage, rebate)
}

// colorizeLogLine delegates to the dashboard package.
func colorizeLogLine(line string) string {
	return dashboard.ColorizeLogLine(line)
}

// formatCPU delegates to the dashboard package.
func formatCPU(cpu string) string {
	return dashboard.FormatCPU(cpu)
}

// formatMem delegates to the dashboard package.
func formatMem(mem string) string {
	return dashboard.FormatMem(mem)
}

// resolveDisplayHost returns the display-friendly host for URLs shown in the dashboard.
// "127.0.0.1" → "localhost", "0.0.0.0" → ethernet IP, anything else → as-is.
func resolveDisplayHost(host string) string {
	if host == "127.0.0.1" {
		return "localhost"
	}
	if host == "0.0.0.0" {
		if ip := getEthernetIP(); ip != "" {
			return ip
		}
		return "localhost" // fallback when no Ethernet IP found
	}
	return host
}

// getEthernetIP returns the first non-loopback IPv4 address of an up interface.
func getEthernetIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if ipv4 := ip.To4(); ipv4 != nil {
				return ipv4.String()
			}
		}
	}
	return ""
}

// rpcBaseURL returns the base HTTP URL for the RPC endpoint (scheme + host).
func rpcBaseURL(host string) string {
	return "http://" + resolveDisplayHost(host)
}

func fetchChainInfo(client *http.Client) chainStat {
	info := chainStat{Checkpoint: "Offline", TxCount: "-", Epoch: "-"}

	// Checkpoint
	rpcPayload := `{"jsonrpc":"2.0","id":1,"method":"sui_getLatestCheckpointSequenceNumber","params":[]}`
	rpcReq, _ := http.NewRequest("POST", "http://localhost:9000", strings.NewReader(rpcPayload))
	rpcReq.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(rpcReq); err == nil { // #nosec G704 -- hardcoded localhost URL
		var res struct {
			Result string `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&res)
		info.Checkpoint = res.Result
		_ = resp.Body.Close()
	}

	// Total transactions
	rpcPayloadTx := `{"jsonrpc":"2.0","id":1,"method":"sui_getTotalTransactionBlocks","params":[]}`
	rpcReqTx, _ := http.NewRequest("POST", "http://localhost:9000", strings.NewReader(rpcPayloadTx))
	rpcReqTx.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(rpcReqTx); err == nil { // #nosec G704 -- hardcoded localhost URL
		var res struct {
			Result string `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&res)
		info.TxCount = res.Result
		_ = resp.Body.Close()
	}

	// Epoch
	rpcPayloadEpoch := `{"jsonrpc":"2.0","id":1,"method":"sui_getLatestSuiSystemState","params":[]}`
	rpcReqEpoch, _ := http.NewRequest("POST", "http://localhost:9000", strings.NewReader(rpcPayloadEpoch))
	rpcReqEpoch.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(rpcReqEpoch); err == nil { // #nosec G704 -- hardcoded localhost URL
		var res struct {
			Result map[string]interface{} `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&res)
		if ep, ok := res.Result["epoch"].(string); ok {
			info.Epoch = ep
		}
		_ = resp.Body.Close()
	}

	// Recent transactions (descending order, up to 20)
	rpcPayloadRecent := `{"jsonrpc":"2.0","id":1,"method":"suix_queryTransactionBlocks","params":[{"options":{"showInput":true,"showEffects":true}},null,20,true]}`
	rpcReqRecent, _ := http.NewRequest("POST", "http://localhost:9000", strings.NewReader(rpcPayloadRecent))
	rpcReqRecent.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(rpcReqRecent); err == nil { // #nosec G704 -- hardcoded localhost URL
		var res struct {
			Result struct {
				Data []struct {
					Digest      string `json:"digest"`
					TimestampMs string `json:"timestampMs"`
					Transaction struct {
						Data struct {
							Sender      string `json:"sender"`
							Transaction struct {
								Kind string `json:"kind"`
							} `json:"transaction"`
						} `json:"data"`
					} `json:"transaction"`
					Effects struct {
						Status struct {
							Status string `json:"status"`
						} `json:"status"`
						GasUsed struct {
							ComputationCost string `json:"computationCost"`
							StorageCost     string `json:"storageCost"`
							StorageRebate   string `json:"storageRebate"`
						} `json:"gasUsed"`
					} `json:"effects"`
				} `json:"data"`
			} `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&res)
		for _, tx := range res.Result.Data {
			d := tx.Digest
			if len(d) > 16 {
				d = d[:8] + ".." + d[len(d)-4:]
			}
			age := "-"
			if ms, err := strconv.ParseInt(tx.TimestampMs, 10, 64); err == nil {
				age = formatAge(time.Since(time.UnixMilli(ms)))
			}
			status := tx.Effects.Status.Status
			if status == "" {
				status = "?"
			}
			kind := tx.Transaction.Data.Transaction.Kind
			if kind == "" {
				kind = "tx"
			}
			sender := tx.Transaction.Data.Sender
			if len(sender) > 14 {
				sender = sender[:6] + ".." + sender[len(sender)-4:]
			}
			gas := formatGas(
				tx.Effects.GasUsed.ComputationCost,
				tx.Effects.GasUsed.StorageCost,
				tx.Effects.GasUsed.StorageRebate,
			)
			info.RecentTxs = append(info.RecentTxs, recentTx{
				Digest:  d,
				Status:  status,
				Kind:    shortKind(kind),
				Age:     age,
				Sender:  sender,
				GasUsed: gas,
			})
		}
		_ = resp.Body.Close()
	}

	return info
}

// parseContainerStats parses docker stats output into sui, postgres, and frontend container stats.
func parseContainerStats(engine string) (sui, pg, fe containerStat) {
	sui = containerStat{Status: "Stopped", CPU: "-", Mem: "-"}
	pg = containerStat{Status: "Stopped", CPU: "-", Mem: "-"}
	fe = containerStat{Status: "Stopped", CPU: "-", Mem: "-"}
	out, err := exec.Command(engine, "stats", "--no-stream", "--format", "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}").Output() // #nosec G204
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(out), "\n") {
		parts := strings.Split(l, "\t")
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		cpu := formatCPU(parts[1])
		mem := formatMem(parts[2])
		if name == container.ContainerSuiPlayground {
			sui = containerStat{Status: "Running", CPU: cpu, Mem: mem}
		}
		if name == container.ContainerPostgres {
			pg = containerStat{Status: "Running", CPU: cpu, Mem: mem}
		}
		if name == container.ContainerFrontend {
			fe = containerStat{Status: "Running", CPU: cpu, Mem: mem}
		}
	}
	return
}

// extractWorldObjects reads the extracted-object-ids.json and returns world objects and package ID.
func extractWorldObjects(workspace string) (objs map[string]string, pkgID string) {
	objs = make(map[string]string)
	extractFile := filepath.Join(workspace, "world-contracts", "deployments", "localnet", "extracted-object-ids.json")
	data, err := os.ReadFile(extractFile) // #nosec G304 -- path constructed from known workspace prefix
	if err != nil {
		return
	}
	var objMap map[string]interface{}
	if json.Unmarshal(data, &objMap) != nil {
		return
	}
	world, ok := objMap["world"].(map[string]interface{})
	if !ok {
		return
	}
	for k, v := range world {
		if str, ok := v.(string); ok {
			if k == "packageId" {
				pkgID = str
			} else {
				objs[k] = str
			}
		}
	}
	return
}

// buildAddresses assembles the role→address map from env vars and derived keys.
func buildAddresses(admin string, envVars map[string]string) map[string]string {
	return dashboard.BuildAddresses(admin, envVars, deriveAddress)
}

func fetchStats(engine, workspace string, snapshot bool) StatsMsg {
	client := &http.Client{Timeout: 1 * time.Second}
	msg := StatsMsg{Chain: fetchChainInfo(client)}
	if snapshot {
		for _, stat := range status.GatherSnapshotContainerStatus(engine) {
			msg.Sui = containerStat{Name: stat.Name, Status: stat.Status, CPU: stat.CPU, Mem: stat.Mem}
		}
		if world, err := status.GatherSnapshotWorld(workspace); err == nil {
			msg.WorldObjs, msg.WorldPkgID, msg.Addresses = world.Objects, world.PackageID, world.Addresses
		}
		return msg
	}
	msg.Sui, msg.Pg, msg.Fe = parseContainerStats(engine)

	// Use pkg/status logic for world info
	st := status.Gather(engine, workspace, "http://localhost:9000")
	msg.WorldObjs = st.World.Objects
	msg.WorldPkgID = st.World.PackageID
	for _, p := range st.World.DiscoveredPkgs {
		msg.DiscoveredPkgs = append(msg.DiscoveredPkgs, statPackage{ID: p.ID, Version: p.Version, Owner: p.Owner})
	}
	msg.Addresses = st.World.Addresses
	msg.Admin = msg.Addresses["Admin"]
	msg.EnvVars = extractEnvVars(workspace)

	for _, a := range st.World.Assemblies {
		msg.Assemblies = append(msg.Assemblies, statAssembly{Name: a.Name, ID: a.ID, Type: a.Type})
	}
	for _, e := range st.World.Extensions {
		msg.Extensions = append(msg.Extensions, statExtension{Name: e.Name, ID: e.ID, Type: e.Type})
	}

	if msg.WorldPkgID != "" && msg.Admin != "" && msg.Admin != "Unknown" && msg.Admin != "Not Found" {
		msg.Events = fetchWorldEvents(client, msg.WorldPkgID, msg.Admin)
	}

	return msg
}

// fetchWorldEvents queries recent events emitted by the world package.
// It queries events by Sender (admin) and filters to those matching the world package ID.
func fetchWorldEvents(client *http.Client, pkgID string, admin string) []worldEvent {
	var events []worldEvent

	// Query events by sender (admin deploys and interacts with world contracts)
	payload := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"suix_queryEvents","params":[{"Sender":"%s"},null,20,true]}`, admin)
	req, _ := http.NewRequest("POST", "http://localhost:9000", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req) // #nosec G704 -- hardcoded localhost URL
	if err != nil {
		return events
	}
	var res struct {
		Result struct {
			Data []struct {
				ID struct {
					TxDigest string `json:"txDigest"`
				} `json:"id"`
				PackageID   string                 `json:"packageId"`
				Module      string                 `json:"transactionModule"`
				Sender      string                 `json:"sender"`
				Type        string                 `json:"type"`
				TimestampMs string                 `json:"timestampMs"`
				ParsedJSON  map[string]interface{} `json:"parsedJson"`
			} `json:"data"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res)
	_ = resp.Body.Close()

	for _, ev := range res.Result.Data {
		// Only include events from the world package
		if ev.PackageID != pkgID {
			continue
		}
		age := "-"
		if ms, err := strconv.ParseInt(ev.TimestampMs, 10, 64); err == nil {
			age = formatAge(time.Since(time.UnixMilli(ms)))
		}
		sender := ev.Sender
		if len(sender) > 14 {
			sender = sender[:6] + ".." + sender[len(sender)-4:]
		}
		eventType := ev.Type
		if idx := strings.LastIndex(eventType, "::"); idx >= 0 {
			eventType = eventType[idx+2:]
		}
		if idx := strings.Index(eventType, "<"); idx >= 0 {
			eventType = eventType[:idx]
		}
		events = append(events, worldEvent{
			EventType:  eventType,
			Module:     ev.Module,
			Sender:     sender,
			Age:        age,
			ParsedJSON: ev.ParsedJSON,
		})
	}

	return events
}

// deriveAddress derives a Sui address from a bech32 private key without
// shelling out to the sui CLI.
func deriveAddress(privkey string) string {
	addr, err := sui.DeriveAddressFromPrivateKey(privkey)
	if err != nil {
		return ""
	}
	return addr
}

// streamContainerLogs starts tailing a container's logs and sends lines with the given prefix.
func streamContainerLogs(ctx context.Context, p *tea.Program, engine, containerName, prefix string) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				cmd := exec.CommandContext(ctx, engine, "logs", "-f", "--tail", "20", containerName) // #nosec G204
				stdout, err := cmd.StdoutPipe()
				cmd.Stderr = cmd.Stdout
				if err == nil {
					if err := cmd.Start(); err == nil {
						scanner := bufio.NewScanner(stdout)
						for scanner.Scan() {
							p.Send(LogMsg(fmt.Sprintf("%s %s", prefix, scanner.Text())))
						}
						_ = cmd.Wait() // Reclaim process
					}
				}
				time.Sleep(2 * time.Second)
			}
		}
	}()
}

func collectLogs(ctx context.Context, p *tea.Program, engine, workspace string) {
	if setup.SnapshotStarted(workspace) {
		id, err := setup.SnapshotContainerID(workspace)
		if err != nil {
			p.Send(LogMsg("Snapshot logs unavailable: " + err.Error()))
			return
		}
		streamContainerLogs(ctx, p, engine, id, "[snapshot]")
		return
	}
	// 1. Sui container logs
	streamContainerLogs(ctx, p, engine, container.ContainerSuiPlayground, "[docker]")

	// 2. Database container logs
	streamContainerLogs(ctx, p, engine, container.ContainerPostgres, "[db]")

	// 3. Frontend container logs
	streamContainerLogs(ctx, p, engine, container.ContainerFrontend, "[frontend]")

	// 4. Deploy logs
	deployLogPath := filepath.Join(workspace, "world-contracts", "deployments", "localnet", "deploy.log")
	// Try to start immediately or retry if missing (during env up)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				if _, err := os.Stat(deployLogPath); err == nil {
					file, err := os.Open(deployLogPath) // #nosec G304 -- path constructed from known workspace prefix
					if err == nil {
						// Seek to near the end
						fileInfo, _ := file.Stat()
						if fileInfo.Size() > 2048 {
							_, _ = file.Seek(-2048, 2)
						}

						reader := bufio.NewReader(file)
						for {
							select {
							case <-ctx.Done():
								_ = file.Close()
								return
							default:
								line, err := reader.ReadString('\n')
								if err != nil {
									time.Sleep(500 * time.Millisecond) // wait for more
									continue
								}
								p.Send(LogMsg(fmt.Sprintf("[deploy] %s", strings.TrimSpace(line))))
							}
						}
					}
				}
				time.Sleep(2 * time.Second)
			}
		}
	}()
}

type model struct {
	engine         string
	workspace      string
	snapshot       bool
	width          int
	height         int
	startTime      time.Time
	suiStat        containerStat
	pgStat         containerStat
	feStat         containerStat
	chainInfo      chainStat
	recentTxs      []recentTx
	objectTrackers []string
	adminAddr      string
	envVars        map[string]string
	worldObjs      map[string]string
	addresses      map[string]string
	worldPkgID     string
	discoveredPkgs []statPackage
	assemblies     []statAssembly
	extensions     []statExtension
	logs           []string
	logScroll      int          // lines scrolled up from the bottom (0 = tailing)
	graphqlOn      bool         // whether GraphQL/Indexer is currently enabled
	frontendOn     bool         // whether the frontend dApp container is enabled
	worldEvents    []worldEvent // recent events from the world package
	restarting     bool         // whether we are in the interactive restart menu
	host           string       // bind address for container ports (from config, default 127.0.0.1)
}

func initialModel(engine string, workspace string) model {
	// Detect whether GraphQL is currently enabled by checking the override file
	gqlOn := false
	feOn := false
	overridePath := filepath.Join(workspace, "builder-scaffold", "docker", "docker-compose.override.yml")
	if data, err := os.ReadFile(overridePath); err == nil { // #nosec G304 -- path constructed from known workspace prefix
		content := string(data)
		if strings.Contains(content, "postgres:") || strings.Contains(content, "SUI_GRAPHQL_ENABLED") {
			gqlOn = true
		}
		if strings.Contains(content, "frontend:") {
			feOn = true
		}
	}

	// Resolve host from config (defaults to 127.0.0.1)
	host := "127.0.0.1"
	if config.Loaded != nil {
		host = config.Loaded.GetHost()
	}

	snapshot := setup.SnapshotStarted(workspace)
	if snapshot {
		engine, gqlOn, feOn = "docker", true, false
	}

	return model{
		engine:     engine,
		workspace:  workspace,
		snapshot:   snapshot,
		startTime:  time.Now(),
		suiStat:    containerStat{Status: "Checking...", CPU: "-", Mem: "-"},
		pgStat:     containerStat{Status: "Checking...", CPU: "-", Mem: "-"},
		feStat:     containerStat{Status: "Checking...", CPU: "-", Mem: "-"},
		adminAddr:  "Checking...",
		graphqlOn:  gqlOn,
		frontendOn: feOn,
		host:       host,
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(
		tickCmd(),
		func() tea.Msg { return fetchStats(m.engine, m.workspace, m.snapshot) },
		tea.SetWindowTitle("efctl dashboard"),
	)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		m.handleMouseScroll(msg)
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case TickMsg:
		return m, tea.Batch(
			tickCmd(),
			func() tea.Msg { return fetchStats(m.engine, m.workspace, m.snapshot) },
		)
	case StatsMsg:
		m.applyStats(msg)
	case restartUpMsg:
		return m, tea.ExecProcess(msg.upCmd, func(err error) tea.Msg {
			if err != nil {
				return LogMsg("Error during restart (up): " + err.Error())
			}
			return LogMsg("Environment restarted successfully.")
		})
	case LogMsg:
		m.logs = append(m.logs, string(msg))
		if len(m.logs) > 500 {
			m.logs = m.logs[len(m.logs)-500:]
		}
	}
	return m, nil
}

// handleMouseScroll adjusts logScroll for mouse wheel events.
func (m *model) handleMouseScroll(msg tea.MouseMsg) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.logScroll += 3
		if ms := m.maxLogScroll(); m.logScroll > ms {
			m.logScroll = ms
		}
	case tea.MouseButtonWheelDown:
		m.logScroll -= 3
		if m.logScroll < 0 {
			m.logScroll = 0
		}
	}
}

// clampScroll clamps logScroll within [0, maxLogScroll].
func (m *model) clampScroll() {
	if ms := m.maxLogScroll(); m.logScroll > ms {
		m.logScroll = ms
	}
	if m.logScroll < 0 {
		m.logScroll = 0
	}
}

// handleKeyMsg processes keyboard input and returns the updated model and command.
func (m model) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.restarting {
		return m.handleRestartKeyMsg(msg)
	}
	return m.handleMainKeyMsg(msg)
}

func (m model) handleRestartKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc":
		m.restarting = false
		return m, nil
	case "f":
		m.restarting = false
		return m.handleRestartFrontend()
	case "b":
		m.restarting = false
		return m.handleRestartBackend(false)
	case "a":
		m.restarting = false
		return m.handleRestartBackend(true)
	}
	return m, nil
}

func (m model) handleMainKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		m.logScroll++
		m.clampScroll()
	case "down", "j":
		m.logScroll--
		m.clampScroll()
	case "home":
		m.logScroll = m.maxLogScroll()
	case "end":
		m.logScroll = 0
	case "pgup":
		m.logScroll += 20
		m.clampScroll()
	case "pgdown":
		m.logScroll -= 20
		m.clampScroll()
	case "r":
		if m.snapshot {
			return m.handleRestartBackend(false)
		}
		m.restarting = true
		return m, nil
	case "d":
		return m.handleEnvDown()
	case "g":
		return m.handleEnableGraphQL()
	case "f":
		if !m.snapshot {
			return m.handleEnableFrontend()
		}
	}
	return m, nil
}

// handleRestartBackend runs env down then env up, preserving --with-graphql and --with-frontend if enabled.
// If restartAll is true, --with-frontend is explicitly added.
func (m model) handleRestartBackend(restartAll bool) (tea.Model, tea.Cmd) {
	args := []string{"env", "up", "-w", m.workspace}
	if m.isGraphQLEnabled() {
		args = append(args, "--with-graphql")
	}
	if m.isFrontendEnabled() || restartAll {
		args = append(args, "--with-frontend")
	}
	downCmd := exec.Command("efctl", "env", "down", "-w", m.workspace) // #nosec G204
	upArgs := args
	return m, tea.ExecProcess(downCmd, func(err error) tea.Msg {
		if err != nil {
			return LogMsg("Error during restart (down): " + err.Error())
		}
		upCmd := exec.Command("efctl", upArgs...) // #nosec G204
		return restartUpMsg{upCmd: upCmd}
	})
}

// handleRestartFrontend restarts only the frontend container asynchronously.
func (m model) handleRestartFrontend() (tea.Model, tea.Cmd) {
	c := exec.Command(m.engine, "restart", container.ContainerFrontend) // #nosec G204
	go func() {
		_ = c.Run()
	}()
	return m, func() tea.Msg {
		return LogMsg("Restarting frontend container...")
	}
}

// handleEnvDown runs efctl env down.
func (m model) handleEnvDown() (tea.Model, tea.Cmd) {
	c := exec.Command("efctl", "env", "down", "-w", m.workspace) // #nosec G204
	return m, tea.ExecProcess(c, func(err error) tea.Msg {
		if err != nil {
			return LogMsg("Error running env down: " + err.Error())
		}
		return LogMsg("Env DOWN completed.")
	})
}

// handleEnableGraphQL enables GraphQL if not already on.
func (m model) handleEnableGraphQL() (tea.Model, tea.Cmd) {
	if !m.isGraphQLEnabled() {
		args := []string{"env", "up", "-w", m.workspace, "--with-graphql"}
		if m.isFrontendEnabled() {
			args = append(args, "--with-frontend")
		}
		c := exec.Command("efctl", args...) // #nosec G204
		return m, tea.ExecProcess(c, func(err error) tea.Msg {
			if err != nil {
				return LogMsg("Error enabling GraphQL: " + err.Error())
			}
			return LogMsg("GraphQL enabled successfully.")
		})
	}
	return m, nil
}

// handleEnableFrontend enables the frontend dApp if not already on.
func (m model) handleEnableFrontend() (tea.Model, tea.Cmd) {
	if !m.isFrontendEnabled() {
		args := []string{"env", "up", "-w", m.workspace, "--with-frontend"}
		if m.isGraphQLEnabled() {
			args = append(args, "--with-graphql")
		}
		c := exec.Command("efctl", args...) // #nosec G204
		return m, tea.ExecProcess(c, func(err error) tea.Msg {
			if err != nil {
				return LogMsg("Error enabling frontend: " + err.Error())
			}
			return LogMsg("Frontend enabled successfully.")
		})
	}
	return m, nil
}

// applyStats updates the model with fresh stats data.
func (m *model) applyStats(msg StatsMsg) {
	m.suiStat = msg.Sui
	m.pgStat = msg.Pg
	m.feStat = msg.Fe
	m.chainInfo = msg.Chain
	m.recentTxs = msg.Chain.RecentTxs
	m.objectTrackers = msg.Objects
	m.adminAddr = msg.Admin
	m.envVars = msg.EnvVars
	m.worldObjs = msg.WorldObjs
	m.addresses = msg.Addresses
	m.worldPkgID = msg.WorldPkgID
	m.discoveredPkgs = msg.DiscoveredPkgs
	m.worldEvents = msg.Events
	m.assemblies = msg.Assemblies
	m.extensions = msg.Extensions
	overridePath := filepath.Join(m.workspace, "builder-scaffold", "docker", "docker-compose.override.yml")
	if data, err := os.ReadFile(overridePath); err == nil { // #nosec G304
		content := string(data)
		m.graphqlOn = strings.Contains(content, "postgres:") || strings.Contains(content, "SUI_GRAPHQL_ENABLED")
		m.frontendOn = strings.Contains(content, "frontend:")
	} else {
		m.graphqlOn = false
		m.frontendOn = false
	}
}

// fileExists returns true if the path exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// borderStr renders s in the border (cyan) colour.
func borderStr(s string) string {
	return dashboard.BorderStr(s)
}

// logViewportRows returns the number of log lines visible in the log panel
func logViewportRows(height, numEvents int) int {
	return dashboard.LogViewportRows(height, numEvents)
}

// maxLogScroll returns the maximum logScroll value so the viewport
// never extends beyond the first log line.
func (m model) maxLogScroll() int {
	viewport := logViewportRows(m.height, len(m.worldEvents))
	max := len(m.logs) - viewport
	if max < 0 {
		return 0
	}
	return max
}

// renderLogo delegates to the dashboard package.
func renderLogo() []string {
	return dashboard.RenderLogo()
}

// overlayLogo delegates to the dashboard package.
func overlayLogo(logLines []string, innerW int) []string {
	return dashboard.OverlayLogo(logLines, innerW)
}

// truncateToWidth delegates to the dashboard package.
func truncateToWidth(s string, maxW int) string {
	return dashboard.TruncateToWidth(s, maxW)
}

// renderToLines delegates to the dashboard package.
func renderToLines(content string, innerW int) []string {
	return dashboard.RenderToLines(content, innerW)
}

// padLines delegates to the dashboard package.
func padLines(lines []string, targetRows, innerW int) []string {
	return dashboard.PadLines(lines, targetRows, innerW)
}

// buildTopBorder delegates to the dashboard package.
func buildTopBorder(leftW, rightW int, leftTitle, rightTitle string) string {
	return dashboard.BuildTopBorder(leftW, rightW, leftTitle, rightTitle)
}

// buildLeftMidBorder delegates to the dashboard package.
func buildLeftMidBorder(leftW int, title string) string {
	return dashboard.BuildLeftMidBorder(leftW, title)
}

// buildMiddleBorder delegates to the dashboard package.
func buildMiddleBorder(totalW, leftW int, title string) string {
	return dashboard.BuildMiddleBorder(totalW, leftW, title)
}

// buildBottomBorder delegates to the dashboard package.
func buildBottomBorder(totalW int, footer string) string {
	return dashboard.BuildBottomBorder(totalW, footer)
}

// buildFullBorder delegates to the dashboard package.
func buildFullBorder(totalW int, title string) string {
	return dashboard.BuildFullBorder(totalW, title)
}

// buildSplitMiddleBorder delegates to the dashboard package.
func buildSplitMiddleBorder(leftW, rightW int, leftTitle, rightTitle string) string {
	return dashboard.BuildSplitMiddleBorder(leftW, rightW, leftTitle, rightTitle)
}

// buildBottomBorderWithJunction delegates to the dashboard package.
func buildBottomBorderWithJunction(totalW, leftW int, footer string) string {
	return dashboard.BuildBottomBorderWithJunction(totalW, leftW, footer)
}

func (m model) View() string {
	if m.width == 0 {
		return "Initializing..."
	}

	header := m.renderHeader()
	headerH := lipgloss.Height(header)

	// ── Layout geometry ──
	leftInner, rightInner, logInner := m.panelWidths()
	hasEvents := len(m.worldEvents) > 0

	// Vertical budget
	available := m.height - headerH
	containerRows := max(4, m.serviceRowCount()+2) // include required top/bottom blank lines
	minTopRows := containerRows + 1 + 3            // Services + divider + minimum Environment rows
	maxTopRows := max(0, available-3)              // keep at least 3 rows for bottom panels
	baseTopRows := max((available*30)/100, max(8, minTopRows))

	envRendered := renderToLines(m.renderEnvContent(), leftInner)
	desiredTopRows := containerRows + 1 + len(envRendered)

	topRows := baseTopRows
	if desiredTopRows > topRows {
		topRows = desiredTopRows
	}
	if topRows > maxTopRows {
		topRows = maxTopRows
	}
	if maxTopRows >= minTopRows && topRows < minTopRows {
		topRows = minTopRows
	}
	if topRows < 0 {
		topRows = 0
	}
	envRows := max(topRows-containerRows-1, 3)
	rightRows := containerRows + envRows + 1
	botRows := max(available-topRows-3, 3)

	// ── Render panel content ──
	containerLines := padLines(renderToLines(m.renderContainerContent(), leftInner), containerRows, leftInner)
	envLines, _ := m.fitEnvLines(envRendered, envRows, leftInner)
	rightLines := padLines(renderToLines(m.renderRightContent(rightRows), rightInner), rightRows, rightInner)

	logW, logLines, eventLines := m.renderBottomPanels(hasEvents, botRows, leftInner, rightInner, logInner)

	// ── Assemble frame ──
	var out strings.Builder
	out.WriteString(header)
	out.WriteByte('\n')
	m.writeTopSection(&out, leftInner, rightInner, containerRows, envRows, containerLines, envLines, rightLines)
	m.writeBottomSection(&out, hasEvents, botRows, leftInner, rightInner, logW, logLines, eventLines)

	return out.String()
}

// fitEnvLines truncates/pads environment lines and appends a warning line when content overflows.
func (m model) fitEnvLines(envRendered []string, envRows, leftInner int) ([]string, int) {
	envLines := padLines(envRendered, envRows, leftInner)
	overflow := max(0, len(envRendered)-envRows)
	if overflow > 0 && envRows > 0 {
		warning := lipgloss.NewStyle().Foreground(yellow).Bold(true).Render(
			fmt.Sprintf("Overflow: +%d lines", overflow),
		)
		warningLine := padLines(renderToLines(warning, leftInner), 1, leftInner)[0]
		envLines[envRows-1] = warningLine
	}
	return envLines, overflow
}

// isGraphQLEnabled returns true when GraphQL/indexer services are enabled in config or already running.
func (m model) isGraphQLEnabled() bool {
	return m.graphqlOn || m.pgStat.Status == "Running"
}

// isFrontendEnabled returns true when frontend is enabled in config or already running.
func (m model) isFrontendEnabled() bool {
	return m.frontendOn || m.feStat.Status == "Running"
}

// serviceRowCount returns how many service rows are currently expected in the Services panel.
func (m model) serviceRowCount() int {
	count := 1 // Sui service is always shown
	if m.snapshot {
		return count
	}
	if m.isGraphQLEnabled() {
		count++
	}
	if m.isFrontendEnabled() {
		count++
	}
	return count
}

// renderHeader builds the header bar showing service status and uptime.
func (m model) renderHeader() string {
	uptime := time.Since(m.startTime).Round(time.Second)
	suiUp := "UP"
	if m.suiStat.Status != "Running" {
		suiUp = "DOWN"
	}
	dbUp := "UP"
	if m.pgStat.Status != "Running" {
		dbUp = "DOWN"
	}
	gqlStatus := "gql:OFF"
	if m.isGraphQLEnabled() {
		gqlStatus = "gql:ON"
	}
	feStatus := "fe:OFF"
	if m.isFrontendEnabled() {
		feStatus = "fe:ON"
	}
	headerTitle := fmt.Sprintf(" efctl dashboard │ sui:%s  db:%s  %s  %s │ Uptime: %v ", suiUp, dbUp, gqlStatus, feStatus, uptime)
	if m.snapshot {
		headerTitle = fmt.Sprintf(" efctl dashboard │ snapshot:%s │ Uptime: %v ", suiUp, uptime)
	}
	padLen := m.width - lipgloss.Width(headerTitle)
	if padLen < 0 {
		padLen = 0
	}
	return headerStyle.Width(m.width).Render(headerTitle + strings.Repeat(" ", padLen))
}

// panelWidths returns the inner widths for left, right, and full-width panels.
func (m model) panelWidths() (leftInner, rightInner, logInner int) {
	leftInner = max((m.width-3)/2, 1)
	rightInner = max(m.width-3-leftInner, 1)
	logInner = max(m.width-2, 1)
	return
}

// renderBottomPanels prepares the events and log line arrays for the bottom section.
func (m model) renderBottomPanels(hasEvents bool, botRows, leftInner, rightInner, logInner int) (int, []string, []string) {
	var eventLines []string
	logW := logInner
	if hasEvents {
		eventLines = padLines(renderToLines(m.renderEventsContent(botRows, leftInner), leftInner), botRows, leftInner)
		logW = rightInner
	}

	endIdx := len(m.logs) - m.logScroll
	if endIdx < 0 {
		endIdx = 0
	}
	startIdx := endIdx - botRows
	if startIdx < 0 {
		startIdx = 0
	}
	visibleLogs := m.logs[startIdx:endIdx]
	coloredLogs := make([]string, len(visibleLogs))
	for i, line := range visibleLogs {
		coloredLogs[i] = colorizeLogLine(line)
	}
	logLines := padLines(renderToLines(strings.Join(coloredLogs, "\n"), logW), botRows, logW)
	logLines = overlayLogo(logLines, logW)
	return logW, logLines, eventLines
}

// writeTopSection writes the Services/Environment + Chain rows to the output.
func (m model) writeTopSection(out *strings.Builder, leftInner, rightInner, containerRows, envRows int, containerLines, envLines, rightLines []string) {
	out.WriteString(buildTopBorder(leftInner, rightInner, "Services", "Chain"))
	out.WriteByte('\n')

	rightIdx := 0
	for i := 0; i < containerRows; i++ {
		out.WriteString(borderStr("│") + containerLines[i] + borderStr("│") + rightLines[rightIdx] + borderStr("│"))
		out.WriteByte('\n')
		rightIdx++
	}

	out.WriteString(buildLeftMidBorder(leftInner, "Environment") + rightLines[rightIdx] + borderStr("│"))
	out.WriteByte('\n')
	rightIdx++

	for i := 0; i < envRows; i++ {
		out.WriteString(borderStr("│") + envLines[i] + borderStr("│") + rightLines[rightIdx] + borderStr("│"))
		out.WriteByte('\n')
		rightIdx++
	}
}

// writeBottomSection writes the Events+Logs (split) or Logs (full-width) rows and footer.
func (m model) writeBottomSection(out *strings.Builder, hasEvents bool, botRows, leftInner, rightInner, logW int, logLines, eventLines []string) {
	logTitle := "Logs ● LIVE"
	if m.logScroll > 0 {
		logTitle = fmt.Sprintf("Logs ‖ PAUSED (↑%d lines)", m.logScroll)
	}

	if hasEvents {
		eventsTitle := fmt.Sprintf("World Events (%d)", len(m.worldEvents))
		if m.logScroll > 0 {
			logTitle = fmt.Sprintf("Logs ‖ PAUSED (↑%d)", m.logScroll)
		}
		out.WriteString(buildSplitMiddleBorder(leftInner, rightInner, eventsTitle, logTitle))
		out.WriteByte('\n')
		for i := 0; i < botRows; i++ {
			out.WriteString(borderStr("│") + eventLines[i] + borderStr("│") + logLines[i] + borderStr("│"))
			out.WriteByte('\n')
		}
	} else {
		out.WriteString(buildMiddleBorder(m.width, leftInner, logTitle))
		out.WriteByte('\n')
		for i := 0; i < botRows; i++ {
			out.WriteString(borderStr("│") + logLines[i] + borderStr("│"))
			out.WriteByte('\n')
		}
	}

	footerKeys := "[r] restart  [d] env down  [↑↓/PgUp/PgDn] scroll  [Home/End] jump  [q] quit"
	if m.restarting {
		footerKeys = "[f] frontend  [b] backend  [a] all  [q/esc] cancel"
	} else if !m.snapshot && (!m.isGraphQLEnabled() || !m.isFrontendEnabled()) {
		extras := ""
		if !m.isGraphQLEnabled() {
			extras += "  [g] enable graphql"
		}
		if !m.isFrontendEnabled() {
			extras += "  [f] enable frontend"
		}
		footerKeys = "[r] restart  [d] env down" + extras + "  [↑↓/PgUp/PgDn] scroll  [Home/End] jump  [q] quit"
	}
	if hasEvents {
		out.WriteString(buildBottomBorderWithJunction(m.width, leftInner, footerKeys))
	} else {
		out.WriteString(buildBottomBorder(m.width, footerKeys))
	}
}

func (m model) renderContainerContent() string {
	var b bytes.Buffer
	type serviceRow struct {
		name     string
		stat     containerStat
		shortcut string
	}

	renderRow := func(name string, stat containerStat, shortcut string) {
		dot := lipgloss.NewStyle().Foreground(green).Bold(true).Render("●")
		if stat.Status == "Stopped" {
			dot = lipgloss.NewStyle().Foreground(red).Bold(true).Render("●")
		} else if stat.Status != "Running" {
			dot = lipgloss.NewStyle().Foreground(yellow).Bold(true).Render("●")
		}

		nameDisplay := name
		if visibleLen := lipgloss.Width(nameDisplay); visibleLen < 14 {
			nameDisplay += strings.Repeat(" ", 14-visibleLen)
		}

		shortcutDisplay := "   "
		if m.restarting && shortcut != "" {
			shortcutDisplay = lipgloss.NewStyle().Foreground(orange).Bold(true).Render(shortcut)
		}
		if visibleLen := lipgloss.Width(shortcutDisplay); visibleLen < 3 {
			shortcutDisplay += strings.Repeat(" ", 3-visibleLen)
		}

		b.WriteString(fmt.Sprintf(" %s %s %s %s %-7s  %s %s\n",
			dot, nameDisplay, shortcutDisplay,
			grayStyle.Render("CPU"), valueStyle.Render(stat.CPU),
			grayStyle.Render("Mem"), valueStyle.Render(stat.Mem)))
	}

	services := []serviceRow{{name: "sui-playground", stat: m.suiStat, shortcut: "[b]"}}
	if m.snapshot {
		services[0].name = "frontier-localnet"
	} else if m.isGraphQLEnabled() {
		services = append(services, serviceRow{name: "database", stat: m.pgStat, shortcut: "[b]"})
	}
	if m.isFrontendEnabled() {
		services = append(services, serviceRow{name: "frontend", stat: m.feStat, shortcut: "[f]"})
	}

	b.WriteString("\n")
	for _, svc := range services {
		renderRow(svc.name, svc.stat, svc.shortcut)
	}
	b.WriteString("\n")
	return b.String()
}

func (m model) renderEnvContent() string {
	var b bytes.Buffer
	shorten := m.hexShortener()

	b.WriteString("\n")
	m.writeEnvConfig(&b, shorten)
	m.writeEnvAddresses(&b, shorten)
	m.writeEnvObjects(&b, shorten)
	m.writeDiscoveredEntities(&b, shorten)

	return b.String()
}

// hexShortener returns a function that abbreviates hex values for readability.
func (m model) hexShortener() func(string) string {
	maxVal := (m.width-3)/2 - 20
	if maxVal < 10 {
		maxVal = 10
	}
	return func(s string) string {
		if len(s) <= maxVal {
			return s
		}
		if strings.HasPrefix(s, "0x") && len(s) > 16 {
			return s[:10] + "…" + s[len(s)-4:]
		}
		return s[:maxVal-1] + "…"
	}
}

// writeEnvConfig writes network/RPC/tenant config lines.
func (m model) writeEnvConfig(b *bytes.Buffer, shorten func(string) string) {
	network := "localnet"
	if v, ok := m.envVars["SUI_NETWORK"]; ok {
		network = v
	}

	leftInner, _, _ := m.panelWidths()

	type item struct {
		label string
		value string
	}
	items := []item{
		{label: " Network:", value: network},
		{label: "RPC:", value: "http://" + resolveDisplayHost(m.host) + ":9000"},
	}
	if v, ok := m.envVars["TENANT"]; ok {
		items = append(items, item{label: "Tenant:", value: v})
	}
	if m.worldPkgID != "" {
		items = append(items, item{label: "World Pkg:", value: shorten(m.worldPkgID)})
	}
	if m.isGraphQLEnabled() {
		items = append(items, item{label: "GraphQL:", value: "http://" + resolveDisplayHost(m.host) + ":9125/graphql"})
	}
	if m.isFrontendEnabled() {
		items = append(items, item{label: "Frontend:", value: "http://" + resolveDisplayHost(m.host) + ":5173"})
	}

	var currentLine strings.Builder
	currentWidth := 0
	for i, it := range items {
		rendered := labelStyle.Render(it.label) + " " + valueStyle.Render(it.value)
		renderedWidth := lipgloss.Width(rendered)

		if currentWidth == 0 {
			currentLine.WriteString(rendered)
			currentWidth = renderedWidth
		} else {
			if currentWidth+3+renderedWidth <= leftInner {
				currentLine.WriteString("   ")
				currentLine.WriteString(rendered)
				currentWidth += 3 + renderedWidth
			} else {
				b.WriteString(currentLine.String() + "\n")
				currentLine.Reset()
				// Trim leading space if we wrap
				trimmedLabel := strings.TrimSpace(it.label)
				rendered = labelStyle.Render(" "+trimmedLabel) + " " + valueStyle.Render(it.value)
				currentLine.WriteString(rendered)
				currentWidth = lipgloss.Width(rendered)
			}
		}

		if i == len(items)-1 {
			b.WriteString(currentLine.String() + "\n")
		}
	}
}

// writeEnvAddresses writes the addresses section.
func (m model) writeEnvAddresses(b *bytes.Buffer, shorten func(string) string) {
	if len(m.addresses) == 0 {
		return
	}
	b.WriteString("\n " + labelStyle.Render("Addresses") + "\n")
	for _, role := range []string{"Admin", "Sponsor", "Player A", "Player B"} {
		if addr, ok := m.addresses[role]; ok {
			b.WriteString(fmt.Sprintf("  %-10s %s\n", labelStyle.Render(role), valueStyle.Render(shorten(addr))))
		}
	}
}

// writeEnvObjects writes the world objects section.
func (m model) writeEnvObjects(b *bytes.Buffer, shorten func(string) string) {
	if len(m.worldObjs) == 0 {
		return
	}
	b.WriteString(fmt.Sprintf("\n "+labelStyle.Render("Objects")+" %s\n", grayStyle.Render(fmt.Sprintf("(%d)", len(m.worldObjs)))))
	knownKeys := []string{"governorCap", "adminAcl", "objectRegistry", "serverAddressRegistry", "energyConfig", "fuelConfig", "gateConfig"}
	for _, key := range knownKeys {
		if v, ok := m.worldObjs[key]; ok {
			b.WriteString(fmt.Sprintf("  %-22s %s\n", labelStyle.Render(humanizeCamelCase(key)), grayStyle.Render(shorten(v))))
		}
	}
	knownSet := make(map[string]bool, len(knownKeys))
	for _, k := range knownKeys {
		knownSet[k] = true
	}
	for k, v := range m.worldObjs {
		if knownSet[k] {
			continue
		}
		b.WriteString(fmt.Sprintf("  %-22s %s\n", labelStyle.Render(humanizeCamelCase(k)), grayStyle.Render(shorten(v))))
	}
}

func (m model) writeDiscoveredEntities(b *bytes.Buffer, shorten func(string) string) {
	if len(m.discoveredPkgs) > 0 {
		b.WriteString(fmt.Sprintf("\n "+labelStyle.Render("Packages")+" %s\n", grayStyle.Render(fmt.Sprintf("(%d)", len(m.discoveredPkgs)))))
		for _, pkg := range m.discoveredPkgs {
			// Aggressively shortened for the packages list as requested
			b.WriteString(fmt.Sprintf("  %s v%s (%s)\n", valueStyle.Render(ui.ShortenAddress(pkg.ID)), pkg.Version, grayStyle.Render(ui.ShortenAddress(pkg.Owner))))
		}
	}

	if len(m.assemblies) == 0 && len(m.extensions) == 0 {
		return
	}

	if len(m.assemblies) > 0 {
		b.WriteString(fmt.Sprintf("\n "+labelStyle.Render("Assemblies")+" %s\n", grayStyle.Render(fmt.Sprintf("(%d)", len(m.assemblies)))))
		for _, a := range m.assemblies {
			b.WriteString(fmt.Sprintf("  %-14s %s %s\n", valueStyle.Render(a.Name), grayStyle.Render(shorten(a.ID)), grayStyle.Render(shorten(a.Type))))
		}
	}

	if len(m.extensions) > 0 {
		b.WriteString(fmt.Sprintf("\n "+labelStyle.Render("Extensions")+" %s\n", grayStyle.Render(fmt.Sprintf("(%d)", len(m.extensions)))))
		for _, e := range m.extensions {
			b.WriteString(fmt.Sprintf("  %-14s %s %s\n", valueStyle.Render(e.Name), grayStyle.Render(shorten(e.ID)), grayStyle.Render(shorten(e.Type))))
		}
	}
}

// humanizeCamelCase delegates to the dashboard package.
func humanizeCamelCase(s string) string {
	return dashboard.HumanizeCamelCase(s)
}

func (m model) renderRightContent(topRows int) string {
	var b bytes.Buffer
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(" %s %s     %s %s\n",
		labelStyle.Render("Checkpoint:"),
		valueStyle.Render(formatWithCommas(m.chainInfo.Checkpoint)),
		labelStyle.Render("Epoch:"),
		valueStyle.Render(m.chainInfo.Epoch)))
	b.WriteString(fmt.Sprintf(" %s %s\n",
		labelStyle.Render("Transactions:"),
		valueStyle.Render(formatWithCommas(m.chainInfo.TxCount))))

	// Recent transactions with column headers — adaptive to available rows
	fixedLines := 3                        // blank + 2 stat lines
	availForTx := topRows - fixedLines - 3 // 3 = blank + title + column header
	if availForTx > 0 && len(m.recentTxs) > 0 {
		b.WriteString("\n " + labelStyle.Render("Recent Transactions") + "\n")
		b.WriteString(grayStyle.Render("  ST  SENDER          TYPE        GAS       AGE") + "\n")
		showCount := availForTx
		if showCount > len(m.recentTxs) {
			showCount = len(m.recentTxs)
		}
		for i := 0; i < showCount; i++ {
			tx := m.recentTxs[i]
			statusIcon := grayStyle.Render(" ?")
			if tx.Status == "success" {
				statusIcon = lipgloss.NewStyle().Foreground(green).Render(" ✓")
			} else if tx.Status == "failure" {
				statusIcon = lipgloss.NewStyle().Foreground(red).Render(" ✗")
			}
			senderStr := grayStyle.Render(fmt.Sprintf("%-14s", tx.Sender))
			kindStr := grayStyle.Render(fmt.Sprintf("%-10s", tx.Kind))
			gasStr := grayStyle.Render(fmt.Sprintf("%9s", tx.GasUsed))
			ageStr := grayStyle.Render(fmt.Sprintf("%5s", tx.Age))
			b.WriteString(fmt.Sprintf("  %s %s  %s %s %s\n", statusIcon, senderStr, kindStr, gasStr, ageStr))
		}
	}
	return b.String()
}

func (m model) renderEventsContent(maxRows int, panelW int) string {
	var b bytes.Buffer
	b.WriteString("\n")

	// Adaptive columns based on panel width
	// Narrow panel: EVENT + MODULE + AGE
	// Wide panel (≥70): add SENDER column
	wide := panelW >= 70
	if wide {
		b.WriteString(grayStyle.Render("  EVENT                        MODULE                SENDER          AGE") + "\n")
	} else {
		b.WriteString(grayStyle.Render("  EVENT                    MODULE          AGE") + "\n")
	}
	showCount := maxRows - 2 // subtract blank + column header line
	if showCount > len(m.worldEvents) {
		showCount = len(m.worldEvents)
	}
	for i := 0; i < showCount; i++ {
		ev := m.worldEvents[i]
		if wide {
			eventStr := valueStyle.Render(fmt.Sprintf("%-28s", ev.EventType))
			moduleStr := grayStyle.Render(fmt.Sprintf("%-20s", ev.Module))
			senderStr := grayStyle.Render(fmt.Sprintf("%-14s", ev.Sender))
			ageStr := grayStyle.Render(fmt.Sprintf("%5s", ev.Age))
			b.WriteString(fmt.Sprintf("  %s  %s  %s  %s\n", eventStr, moduleStr, senderStr, ageStr))
		} else {
			eventStr := valueStyle.Render(fmt.Sprintf("%-24s", ev.EventType))
			moduleStr := grayStyle.Render(fmt.Sprintf("%-14s", ev.Module))
			ageStr := grayStyle.Render(fmt.Sprintf("%5s", ev.Age))
			b.WriteString(fmt.Sprintf("  %s  %s  %s\n", eventStr, moduleStr, ageStr))
		}
	}
	return b.String()
}
