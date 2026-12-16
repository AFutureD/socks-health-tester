package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/metacubex/mihomo/log"
	"github.com/proxypulse/healthcore/internal/netenv"
	"github.com/proxypulse/healthcore/internal/server"
)

func main() {
	port := flag.Int("port", 0, "监听端口（0 表示自动分配空闲端口）")
	token := flag.String("token", "", "API 鉴权 Token（留空自动生成）")
	watchStdin := flag.Bool("watch-stdin", true, "父进程关闭标准输入时自动退出，防止僵尸进程")
	flag.Parse()

	// Keep mihomo internal logs quiet on stdout so stdout stays clean for startup JSON handshake
	log.SetLevel(log.SILENT)

	// Bind mihomo outbound & DNS directly to physical NIC to bypass active host TUN/Fake-IP
	envInfo := netenv.Init()

	authToken := *token
	if authToken == "" {
		var b [16]byte
		_, _ = rand.Read(b[:])
		authToken = hex.EncodeToString(b[:])
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动监听失败: %v\n", err)
		os.Exit(1)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	apiServer := server.New(authToken, stop)
	httpSrv := &http.Server{
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Emit single-line JSON readiness banner to stdout for parent process / external clients
	readyMsg, _ := json.Marshal(map[string]any{
		"ready":             true,
		"port":              actualPort,
		"token":             authToken,
		"coreVersion":       server.CoreVersion,
		"mihomoVersion":     server.MihomoVersion,
		"physicalInterface": envInfo.PhysicalInterface,
		"detectedTun":       envInfo.DetectedTun,
		"bypassingTun":      envInfo.BypassingTun,
	})
	fmt.Println(string(readyMsg))

	if *watchStdin {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "HTTP 服务异常退出: %v\n", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
}
