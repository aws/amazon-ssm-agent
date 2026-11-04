// Copyright 2026 Amazon.com, Inc. or its affiliates. All Rights Reserved.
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

//go:build linux

package network

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"syscall"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/stretchr/testify/assert"
)

// keepAlive returns the TCP keep-alive idle and probe interval (seconds) of the connection tr opens.
func keepAlive(t *testing.T, tr *http.Transport) (idle, interval int) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		raw, err := info.Conn.(*net.TCPConn).SyscallConn()
		if assert.NoError(t, err) {
			_ = raw.Control(func(fd uintptr) {
				idle, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
				interval, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_KEEPINTVL)
			})
		}
	}}
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	resp, err := (&http.Client{Transport: tr}).Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if assert.NoError(t, err) {
		resp.Body.Close()
	}
	return idle, interval
}

func TestDialTimeoutKeepsDefaultKeepAlive(t *testing.T) {
	newTransport := func() *http.Transport {
		return GetDefaultTransport(logmocks.NewMockLog(), appconfig.DefaultConfig())
	}
	wantIdle, wantInterval := keepAlive(t, newTransport())

	gotIdle, gotInterval := keepAlive(t, WithDialTimeout(logmocks.NewMockLog(), newTransport(), 3*time.Second))

	assert.Equal(t, 30, wantIdle, "Go default transport keep-alive idle changed; revisit the pinned 30s")
	assert.Equal(t, wantIdle, gotIdle)
	assert.Equal(t, wantInterval, gotInterval)
}
