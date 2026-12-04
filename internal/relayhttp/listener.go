package relayhttp

import (
	"net"
	"sync"
)

// LimitListener applies a hard cap before accepting a new transport connection.
func LimitListener(listener net.Listener, maxConnections int) net.Listener {
	return &limitListener{
		Listener: listener, connections: make(chan struct{}, maxConnections), closed: make(chan struct{}),
	}
}

type limitListener struct {
	net.Listener
	connections chan struct{}
	closed      chan struct{}
	once        sync.Once
	closeErr    error
}

func (listener *limitListener) Accept() (net.Conn, error) {
	select {
	case listener.connections <- struct{}{}:
	case <-listener.closed:
		return nil, net.ErrClosed
	}
	conn, err := listener.Listener.Accept()
	if err != nil {
		<-listener.connections
		return nil, err
	}
	return &limitedConn{Conn: conn, release: func() { <-listener.connections }}, nil
}

func (listener *limitListener) Close() error {
	listener.once.Do(func() {
		close(listener.closed)
		listener.closeErr = listener.Listener.Close()
	})
	return listener.closeErr
}

type limitedConn struct {
	net.Conn
	once     sync.Once
	release  func()
	closeErr error
}

func (conn *limitedConn) Close() error {
	conn.once.Do(func() {
		conn.closeErr = conn.Conn.Close()
		conn.release()
	})
	return conn.closeErr
}
