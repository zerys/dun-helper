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
	dest := ss2022Echo(t)
	now := time.Now().UTC()
	st := &State{IP4: "127.0.0.1", SS2022: testSS2022(userTestPort(t))}
	reg := &UserRegistry{}
	startServer := func(at time.Time) func() {
		t.Helper()
		cfg, _ := sbConfigWithUsers(st, reg, at)
		cfg["inbounds"].([]any)[0].(map[string]any)["listen"] = "127.0.0.1"
		cfg["route"] = map[string]any{"final": "direct"}
		return startUserTestSingBox(t, binary, cfg, st.SS2022.Port)
	}
	startClient := func(link string, serverKeyOnly bool) string {
		t.Helper()
		out, err := parseSS(link)
		if err != nil {
			t.Fatal("cannot import generated SS2022 link")
		}
		if serverKeyOnly {
			out.Config["password"] = st.SS2022.ServerKey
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
	stop := startServer(now)
	link := defaultManagedUserLinks(st).Links[0]
	primary := startClient(link, false)
	check("default", primary, true)
	check("shared key alone", startClient(link, true), false)
	u, err := mutateUsers(reg, st, UserRequest{Action: "add", Name: "alice", Expires: "1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	links, err := managedUserLinks(st, u, now)
	if err != nil || len(links.Links) != 1 {
		t.Fatal("missing account link")
	}
	extra := startClient(links.Links[0], false)
	check("unregistered", extra, false)
	stop()
	stop = startServer(now)
	check("registered", extra, true)
	check("unchanged default", primary, true)
	stop()
	u.Enabled = false
	stop = startServer(now)
	check("disabled", extra, false)
	check("default after disable", primary, true)
	stop()
	u.Enabled = true
	startServer(*u.ExpiresAt)
	check("expired", extra, false)
	check("default after expiry", primary, true)
}
