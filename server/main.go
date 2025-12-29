package main

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// ---------- types ----------

type ClientID string

type ClientProfile struct {
	Name string
	Impl string
}

type ConnectionInfo struct {
	RemoteIP    string
	RemotePort  int
	ConnectedAt time.Time
}

type Connection struct {
	rw   *bufio.ReadWriter
	lock sync.Mutex
}

func (c *Connection) WriteLine(s string) {
	c.lock.Lock()
	defer c.lock.Unlock()
	_, _ = c.rw.WriteString(s + "\n")
	_ = c.rw.Flush()
}

type User struct {
	ID      ClientID
	Profile ClientProfile
	Conn    ConnectionInfo
	Link    *Connection

	Channel *Channel
}

type Channel struct {
	Name      string
	Users     map[ClientID]*User
	CreatedAt time.Time
}

type Server struct {
	Addr     string
	Listener net.Listener

	Users    map[ClientID]*User
	Channels map[string]*Channel
	lock     sync.Mutex
}

// ---------- server ----------

func NewServer(addr string) *Server {
	return &Server{
		Addr:     addr,
		Users:    make(map[ClientID]*User),
		Channels: make(map[string]*Channel),
	}
}

func (s *Server) Start() error {
	l, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	s.Listener = l

	logrus.WithField("addr", s.Addr).Info("server started")
	go s.acceptLoop()
	return nil
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.Listener.Accept()
		if err != nil {
			continue
		}
		go s.handleConn(conn)
	}
}

// ---------- connection ----------

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()

	addr := conn.RemoteAddr().(*net.TCPAddr)
	info := ConnectionInfo{
		RemoteIP:    addr.IP.String(),
		RemotePort:  addr.Port,
		ConnectedAt: time.Now(),
	}

	rw := bufio.NewReadWriter(
		bufio.NewReader(conn),
		bufio.NewWriter(conn),
	)

	link := &Connection{rw: rw}

	link.WriteLine("NC?")
	line, err := rw.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "yes" {
		return
	}

	link.WriteLine("Enter your name (ascii only):")
	name, err := rw.ReadString('\n')
	if err != nil {
		return
	}
	name = strings.TrimSpace(name)

	if name == "" || !isASCII(name) {
		link.WriteLine("ERR invalid name")
		return
	}

	id := ClientID(fmt.Sprintf("%x", time.Now().UnixNano()))

	user := &User{
		ID: id,
		Profile: ClientProfile{
			Name: name,
			Impl: "nc",
		},
		Conn: info,
		Link: link,
	}

	s.lock.Lock()
	s.Users[id] = user
	s.lock.Unlock()

	link.WriteLine("Welcome " + displayName(user))
	link.WriteLine("Commands: /join <channel>")

	s.readLoop(user)
	s.cleanup(user)
}

// ---------- input loop ----------

func (s *Server) readLoop(u *User) {
	for {
		line, err := u.Link.rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "/") {
			s.handleCommand(u, line)
		} else {
			if u.Channel == nil {
				u.Link.WriteLine("ERR not in channel")
				continue
			}
			s.broadcast(u.Channel,
				fmt.Sprintf("[%s] %s: %s",
					u.Channel.Name, displayName(u), line),
			)
		}
	}
}

// ---------- commands ----------

func (s *Server) handleCommand(u *User, line string) {
	parts := strings.SplitN(line[1:], " ", 2)

	switch parts[0] {
	case "join":
		if len(parts) != 2 {
			u.Link.WriteLine("ERR usage: /join <channel>")
			return
		}
		s.joinChannel(u, parts[1])
	default:
		u.Link.WriteLine("ERR unknown command")
	}
}

func (s *Server) joinChannel(u *User, name string) {
	s.lock.Lock()
	defer s.lock.Unlock()

	if u.Channel != nil {
		s.leaveChannel(u)
	}

	ch, ok := s.Channels[name]
	if !ok {
		ch = &Channel{
			Name:      name,
			Users:     make(map[ClientID]*User),
			CreatedAt: time.Now(),
		}
		s.Channels[name] = ch
	}

	ch.Users[u.ID] = u
	u.Channel = ch

	s.broadcast(ch,
		fmt.Sprintf("[%s] * %s joined",
			ch.Name, displayName(u)),
	)
}

// ---------- broadcast ----------

func (s *Server) broadcast(ch *Channel, msg string) {
	for _, u := range ch.Users {
		u.Link.WriteLine(msg)
	}
	logrus.WithField("channel", ch.Name).Info(msg)
}

// ---------- cleanup ----------

func (s *Server) leaveChannel(u *User) {
	ch := u.Channel
	delete(ch.Users, u.ID)

	s.broadcast(ch,
		fmt.Sprintf("[%s] * %s left",
			ch.Name, displayName(u)),
	)

	if len(ch.Users) == 0 {
		delete(s.Channels, ch.Name)
	}
	u.Channel = nil
}

func (s *Server) cleanup(u *User) {
	s.lock.Lock()
	defer s.lock.Unlock()

	if u.Channel != nil {
		s.leaveChannel(u)
	}
	delete(s.Users, u.ID)

	logrus.WithField("id", u.ID).Info("disconnected")
}

// ---------- helpers ----------

func displayName(u *User) string {
	id := string(u.ID)
	if len(id) > 4 {
		id = id[len(id)-4:]
	}
	return fmt.Sprintf("%s#%s", u.Profile.Name, id)
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

// ---------- entry ----------

func main() {
	logrus.SetLevel(logrus.InfoLevel)
	logrus.SetFormatter(&logrus.TextFormatter{
		ForceColors:            true,
		DisableLevelTruncation: true,
		PadLevelText:           true,
	})

	s := NewServer(":9000")
	if err := s.Start(); err != nil {
		logrus.Error(err)
		return
	}

	select {}
}
