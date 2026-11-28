package kick

import (
	"bufio"
	"encoding/json"
	"errors"
	"streampoint.farmer/internal/resources"
	"streampoint.farmer/internal/rewards"
	"io"
	"os/exec"
	"sync"
	"time"
)

// The helper owns network access. Its public messages never contain the session.
type activeChannelEvent struct {
	Channel     string `json:"channel"`
	Tracking    bool   `json:"tracking"`
	WatchEvents uint64 `json:"watchEvents"`
}
type event struct {
	Quote          *rewards.Quote       `json:"quote"`
	State          string               `json:"state"`
	Message        string               `json:"message"`
	ActiveChannels []activeChannelEvent `json:"activeChannels"`
	PausedChannels []string             `json:"pausedChannels"`
	Type           string               `json:"type"`
	UserID         uint64               `json:"userId"`
	Login          string               `json:"login"`
	Kind           string               `json:"kind"`
	Status         string               `json:"status"`
	Channel        string               `json:"channel"`
	ChannelID      *uint64              `json:"channelId"`
	Points         *int64               `json:"points"`
	VerifiedAt     int64                `json:"verifiedAt"`
	LastIncreaseAt *int64               `json:"lastIncreaseAt"`
	Tracking       bool                 `json:"tracking"`
	WatchEvents    uint64               `json:"watchEvents"`
	Channels       []channelEvent       `json:"channels"`
}
type channelEvent struct {
	Channel    string  `json:"channel"`
	ChannelID  *uint64 `json:"channelId"`
	Points     *int64  `json:"points"`
	VerifiedAt *int64  `json:"verifiedAt"`
	Live       bool    `json:"live"`
	Eligible   bool    `json:"eligible"`
	Viewers    uint64  `json:"viewers"`
}
type process struct {
	cmd   *exec.Cmd
	input io.WriteCloser
	mu    sync.Mutex
	done  chan struct{}
	once  sync.Once
	err   error
}

func launch(binary string, input any, onEvent func(event), onExit func(error)) (*process, error) {
	cmd := exec.Command(binary)
	// Sessions travel only through stdin, never arguments or inherited environment.
	cmd.Env = []string{"LANG=C.UTF-8"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, errors.New("native Kick helper unavailable; install the bundled streampoint-kick executable")
	}
	unregister := resources.Register(cmd.Process.Pid)
	p := &process{cmd: cmd, input: stdin, done: make(chan struct{})}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 64*1024)
		malformed := false
		for scanner.Scan() {
			var message event
			if json.Unmarshal(scanner.Bytes(), &message) != nil || message.Type == "" {
				malformed = true
				_ = cmd.Process.Kill()
				break
			}
			onEvent(message)
		}
		if scanner.Err() != nil {
			malformed = true
			_ = cmd.Process.Kill()
		}
		err := cmd.Wait()
		unregister()
		if malformed {
			err = errors.New("invalid Kick worker observation")
		}
		p.err = err
		onExit(err)
		close(p.done)
	}()
	if err := p.send(input); err != nil {
		p.stop()
		return nil, errors.New("Kick worker input unavailable")
	}
	return p, nil
}
func (p *process) send(input any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return json.NewEncoder(p.input).Encode(input)
}
func (p *process) stop() {
	p.once.Do(func() { p.mu.Lock(); _ = p.input.Close(); p.mu.Unlock() })
	select {
	case <-p.done:
	case <-time.After(8 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
