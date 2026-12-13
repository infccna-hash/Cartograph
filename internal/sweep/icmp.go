// Package sweep finds live hosts in an address range (ICMP echo, "ping")
// and reads the collector's own ARP cache.
//
// NETWORKING NOTE: what a ping sweep can and cannot prove
//
// We send an ICMP Echo Request (type 8) to every address and wait for an
// Echo Reply (type 0). A reply PROVES the address is in use right now.
// Silence proves NOTHING: firewalls and ACLs often drop ICMP, and a busy
// device may just be slow. So a silent address is reported as "unknown",
// never as "down" or "free". (Constitution rule 1: never invent facts.)
package sweep

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// Pinger answers "which of these addresses replied to ping?".
type Pinger interface {
	Sweep(ctx context.Context, targets []string) (map[string]time.Duration, error)
}

// ICMPPinger sends real ICMP echo requests.
//
// It first tries an "unprivileged" ICMP socket (Linux lets normal users ping
// through it when net.ipv4.ping_group_range allows their group, which is the
// default on Ubuntu). If that fails it tries a raw socket, which needs root
// or the CAP_NET_RAW capability.
type ICMPPinger struct {
	Timeout time.Duration // how long to wait for late replies after the last send
	Rounds  int           // how many times to send to hosts that have not answered
}

// Sweep implements Pinger. The result maps each address that answered to its
// round-trip time.
func (p ICMPPinger) Sweep(ctx context.Context, targets []string) (map[string]time.Duration, error) {
	if p.Timeout == 0 {
		p.Timeout = time.Second
	}
	if p.Rounds == 0 {
		p.Rounds = 2
	}
	conn, network, err := listen()
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	var mu sync.Mutex
	alive := map[string]time.Duration{}
	sentAt := map[int]time.Time{} // sequence number -> send time
	seqTarget := map[int]string{}

	// Reader: collect replies until the connection is closed.
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 1500)
		for {
			n, peer, err := conn.ReadFrom(buf)
			if err != nil {
				return // deadline or closed: we are finished
			}
			msg, err := icmp.ParseMessage(1, buf[:n]) // 1 = ICMPv4 protocol number
			if err != nil || msg.Type != ipv4.ICMPTypeEchoReply {
				continue
			}
			echo, ok := msg.Body.(*icmp.Echo)
			if !ok {
				continue
			}
			from := peerIP(peer)
			mu.Lock()
			// Match on sequence AND source address, so a stray reply from
			// somewhere else is never counted as a live host.
			if t, ok := seqTarget[echo.Seq]; ok && t == from {
				if _, seen := alive[from]; !seen {
					alive[from] = time.Since(sentAt[echo.Seq])
				}
			}
			mu.Unlock()
		}
	}()

	pid := os.Getpid() & 0xffff
	seq := 0
	for round := 0; round < p.Rounds; round++ {
		for _, t := range targets {
			if ctx.Err() != nil {
				break
			}
			mu.Lock()
			_, already := alive[t]
			mu.Unlock()
			if already {
				continue
			}
			seq = (seq + 1) & 0xffff
			msg := icmp.Message{
				Type: ipv4.ICMPTypeEcho, Code: 0,
				Body: &icmp.Echo{ID: pid, Seq: seq, Data: []byte("cartograph")},
			}
			b, err := msg.Marshal(nil)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			sentAt[seq] = time.Now()
			seqTarget[seq] = t
			mu.Unlock()
			if _, err := conn.WriteTo(b, dest(network, t)); err != nil {
				continue // e.g. "no route to host": no reply, so stays unknown
			}
			// Pace the sends (about 500 per second) so we do not flood a lab.
			time.Sleep(2 * time.Millisecond)
		}
		// Give late replies time to arrive before the next round.
		time.Sleep(p.Timeout)
	}
	_ = conn.SetReadDeadline(time.Now()) // makes ReadFrom return, which stops the reader
	<-done
	return alive, nil
}

func listen() (*icmp.PacketConn, string, error) {
	c, err := icmp.ListenPacket("udp4", "0.0.0.0") // unprivileged
	if err == nil {
		return c, "udp4", nil
	}
	c, err2 := icmp.ListenPacket("ip4:icmp", "0.0.0.0") // raw, needs root
	if err2 == nil {
		return c, "ip4:icmp", nil
	}
	return nil, "", errors.Join(
		fmt.Errorf("cannot open an ICMP socket: unprivileged: %v; raw: %v", err, err2),
		errors.New("fix: run with sudo, or allow unprivileged ping: sudo sysctl -w net.ipv4.ping_group_range=\"0 2147483647\""),
	)
}

func dest(network, ip string) net.Addr {
	if network == "udp4" {
		return &net.UDPAddr{IP: net.ParseIP(ip)}
	}
	return &net.IPAddr{IP: net.ParseIP(ip)}
}

func peerIP(a net.Addr) string {
	switch v := a.(type) {
	case *net.UDPAddr:
		return v.IP.String()
	case *net.IPAddr:
		return v.IP.String()
	}
	return a.String()
}
