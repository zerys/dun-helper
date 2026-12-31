package main

import (
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// Use a single loopback destination for both protocols. No external traffic,
// public listeners, privileged service operations or production secrets.
func ss2022Echo(t *testing.T) int {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tcp.Close() })
	udp, err := net.ListenPacket("udp4", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			io.Copy(conn, conn)
			conn.Close()
		}
	}()
	go func() {
		var b [1024]byte
		for {
			n, addr, err := udp.ReadFrom(b[:])
			if err != nil {
				return
			}
			udp.WriteTo(b[:n], addr)
		}
	}()
	return tcp.Addr().(*net.TCPAddr).Port
}

func TestSingBoxSS2022Traffic(t *testing.T) {
	binary := userTestSingBox(t)
	for _, method := range ss2022Methods {
		t.Run(method.name, func(t *testing.T) {
			testSSPasswordRotation(t, binary, method.name)
		})
	}
}

func testSSPasswordRotation(t *testing.T, binary, method string) {
	t.Helper()
	dest := ss2022Echo(t)
	port := userTestPort(t)
	st := &State{IP4: "127.0.0.1", SS: &SS{Port: port, PubPort: port, Method: method, Password: newSSPassword(method)}}
	startServer := func() func() {
		t.Helper()
		cfg, _ := sbConfig(st)
		cfg["inbounds"].([]any)[0].(map[string]any)["listen"] = "127.0.0.1"
		cfg["route"] = map[string]any{"final": "direct"}
		return startUserTestSingBox(t, binary, cfg, st.SS.Port)
	}
	startClient := func(link string) string {
		t.Helper()
		out, err := parseSS(link)
		if err != nil {
			t.Fatal("cannot import generated SS2022 link")
		}
		out.Config["tag"] = "client"
		port := userTestPort(t)
		cfg := map[string]any{
			"log": map[string]any{"level": "error"},
			"inbounds": []any{map[string]any{
				"type": "direct", "listen": "127.0.0.1", "listen_port": port,
			}},
			"outbounds": []any{out.Config},
			"route": map[string]any{"rules": []any{map[string]any{
				"action": "route", "outbound": "client", "override_address": "127.0.0.1", "override_port": dest,
			}}},
		}
		startUserTestSingBox(t, binary, cfg, port)
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	check := func(label, address string, want bool) {
		t.Helper()
		for _, network := range []string{"tcp", "udp"} {
			conn, err := net.DialTimeout(network, address, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			timeout := 2 * time.Second
			if !want {
				timeout = 450 * time.Millisecond
			}
			conn.SetDeadline(time.Now().Add(timeout))
			message := []byte(randHex(32))
			_, err = conn.Write(message)
			buf := make([]byte, len(message))
			if err == nil {
				_, err = io.ReadFull(conn, buf)
			}
			conn.Close()
			if got := err == nil && string(buf) == string(message); got != want {
				t.Fatalf("%s %s authenticated = %t, want %t (%v)", label, network, got, want, err)
			}
		}
	}
	stop := startServer()
	link := defaultManagedUserLinks(st).Links[0]
	primary := startClient(link)
	check("original password", primary, true)
	stop()
	st.SS.Password = newSSPassword(st.SS.Method)
	startServer()
	check("old password after reset", primary, false)
	check("new password", startClient(defaultManagedUserLinks(st).Links[0]), true)
}
