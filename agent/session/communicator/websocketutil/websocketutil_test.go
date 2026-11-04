// Copyright 2017 Amazon.com, Inc. or its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License"). You may not
// use this file except in compliance with the License. A copy of the
// License is located at
//
// http://aws.amazon.com/apache2.0/
//
// or in the "license" file accompanying this file. This file is distributed
// on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
// either express or implied. See the License for the specific language governing
// permissions and limitations under the License.

// Package websocketutil contains methods for interacting with websocket connections.
package websocketutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/aws/amazon-ssm-agent/agent/network"
	"github.com/aws/amazon-ssm-agent/agent/network/networktest"
	mgsConfig "github.com/aws/amazon-ssm-agent/agent/session/config"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

var dialerInput = &websocket.Dialer{
	TLSClientConfig: network.GetDefaultTLSConfig(log.NewMockLog(), appconfig.DefaultConfig()),
	Proxy:           http.ProxyFromEnvironment,
	WriteBufferSize: mgsConfig.ControlChannelWriteBufferSizeLimit,
}

func handlerToBeTested(w http.ResponseWriter, req *http.Request) {
	conn, err := upgrader.Upgrade(w, req, nil)
	if err != nil {
		http.Error(w, fmt.Sprintf("cannot upgrade: %v", err), http.StatusInternalServerError)
	}
	mt, p, err := conn.ReadMessage()

	if err != nil {
		return
	}
	conn.WriteMessage(mt, []byte("hello "+string(p)))
}

func TestWebsocketUtilOpenCloseConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	var log = log.NewMockLog()
	appConfig := appconfig.SsmagentConfig{}
	var ws = NewWebsocketUtil(log, appConfig, nil)
	conn, _ := ws.OpenConnection(u.String(), http.Header{})
	assert.NotNil(t, conn, "Open connection failed.")

	err := ws.CloseConnection(conn)
	assert.Nil(t, err, "Error closing the websocket connection.")
}

func TestWebsocketUtilOpenCloseConnectionWithWriteBuffer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	var log = log.NewMockLog()
	appConfig := appconfig.SsmagentConfig{}
	var ws = NewWebsocketUtil(log, appConfig, dialerInput)
	conn, _ := ws.OpenConnection(u.String(), http.Header{})
	assert.NotNil(t, conn, "Open connection failed.")

	err := ws.CloseConnection(conn)
	assert.Nil(t, err, "Error closing the websocket connection.")
}

func TestWebsocketUtilOpenConnectionInvalidUrl(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	var log = log.NewMockLog()

	appConfig := appconfig.SsmagentConfig{}
	var ws = NewWebsocketUtil(log, appConfig, nil)
	conn, _ := ws.OpenConnection("InvalidUrl", http.Header{})
	assert.Nil(t, conn, "Open connection failed.")
}

func TestSendMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	var log = log.NewMockLog()

	appConfig := appconfig.SsmagentConfig{}
	var ws = NewWebsocketUtil(log, appConfig, nil)
	conn, _ := ws.OpenConnection(u.String(), http.Header{})
	assert.NotNil(t, conn, "Open connection failed.")
	err := conn.WriteMessage(websocket.TextMessage, []byte("testing testing"))
	assert.Nil(t, err)
}

func TestSendMessageWithWriteBuffer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	var log = log.NewMockLog()

	appConfig := appconfig.SsmagentConfig{}
	var ws = NewWebsocketUtil(log, appConfig, dialerInput)
	conn, _ := ws.OpenConnection(u.String(), http.Header{})
	assert.NotNil(t, conn, "Open connection failed.")
	err := conn.WriteMessage(websocket.TextMessage, []byte("testing testing"))
	assert.Nil(t, err)
}

func TestConnectDeadlineFollowsTheDialer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handlerToBeTested))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	u.Scheme = "ws"
	config := appconfig.DefaultConfig()
	config.Mgs.ControlChannelDialTimeoutMillis = 7000
	config.Mgs.DataChannelDialTimeoutMillis = 9000
	for _, tc := range []struct {
		name    string
		dialer  func() *websocket.Dialer
		seconds float64
	}{
		{"nil dialer ignores both configured limits", func() *websocket.Dialer { return nil }, 0},
		{"3s dialer", func() *websocket.Dialer { return NewDialer(log.NewMockLog(), config, 3000) }, 3},
	} {
		connectAllowed := networktest.DialDeadline(t) // before NewDialer, which captures network.DialControl

		ws := NewWebsocketUtil(log.NewMockLog(), config, tc.dialer())
		conn, err := ws.OpenConnection(u.String(), http.Header{})

		if assert.NoError(t, err, tc.name) {
			ws.CloseConnection(conn)
		}
		assert.InDelta(t, tc.seconds, connectAllowed().Seconds(), 0.5, tc.name)
	}
}

func TestNewDialerSetsHandshakeAndProxy(t *testing.T) {
	d := NewDialer(log.NewMockLog(), appconfig.DefaultConfig(), 7000)

	assert.Equal(t, 12*time.Second, d.HandshakeTimeout, "7s dial plus the 5s handshake allowance")
	assert.Equal(t, reflect.ValueOf(http.ProxyFromEnvironment).Pointer(), reflect.ValueOf(d.Proxy).Pointer(), "proxy from the environment")
	assert.NotNil(t, d.TLSClientConfig)
}

func TestNewDialerZeroLeavesDialUnbounded(t *testing.T) {
	d := NewDialer(log.NewMockLog(), appconfig.DefaultConfig(), 0)

	assert.Zero(t, d.HandshakeTimeout)
	assert.Nil(t, d.NetDialContext)
}

func TestWebsocketConnectFailureLogsAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	addr := listener.Addr().String()
	listener.Close()
	mockLog := log.NewMockLog()

	_, err = NewDialer(mockLog, appconfig.DefaultConfig(), 7000).NetDialContext(context.Background(), "tcp", addr)

	assert.Error(t, err)
	var debugs [][]interface{}
	for _, c := range mockLog.Calls {
		if c.Method == "Debugf" && strings.HasPrefix(c.Arguments.String(0), "Connect to %s failed") {
			debugs = append(debugs, c.Arguments.Get(1).([]interface{}))
		}
	}
	if assert.Len(t, debugs, 1) {
		assert.Equal(t, addr, debugs[0][0])
	}
}

func TestOpenConnectionUsesTheSuppliedDialer(t *testing.T) {
	dialed := false
	supplied := &websocket.Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("stop")
	}}
	config := appconfig.DefaultConfig()
	config.Mgs.ControlChannelDialTimeoutMillis = 7000

	_, err := NewWebsocketUtil(log.NewMockLog(), config, supplied).OpenConnection("ws://example.invalid/", http.Header{})

	assert.Error(t, err)
	assert.True(t, dialed, "the supplied dialer is used, not a new one")
}
