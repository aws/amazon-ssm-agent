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

package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/stretchr/testify/assert"
)

// connectFailures returns the params of each connect-failure Debugf; other Debugf calls are ignored.
func connectFailures(mockLog *logmocks.Mock) [][]interface{} {
	var failures [][]interface{}
	for _, c := range mockLog.Calls {
		if c.Method == "Debugf" && c.Arguments.String(0) == connectFailedMsg {
			failures = append(failures, c.Arguments.Get(1).([]interface{}))
		}
	}
	return failures
}

func TestRefusedConnectLogsItsAddress(t *testing.T) {
	// A closed loopback port refuses at once, so the real dial reports a failed address without a network.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	addr := listener.Addr().String()
	listener.Close()
	mockLog := logmocks.NewMockLog()

	tr := WithDialTimeout(mockLog, GetDefaultTransport(mockLog, appconfig.DefaultConfig()), 3*time.Second)
	_, err = (&http.Client{Transport: tr}).Get("http://" + addr)

	assert.Error(t, err)
	failures := connectFailures(mockLog)
	if assert.Len(t, failures, 1) {
		assert.Equal(t, addr, failures[0][0])
		assert.NotNil(t, failures[0][1], "the log line carries the connect error")
		msg := fmt.Sprintf(connectFailedMsg, failures[0]...)
		assert.Contains(t, msg, "check this address is reachable")
		assert.NotContains(t, msg, "%!", "format verbs and args out of step")
	}
}

func TestCanceledOrGoodConnectIsNotLogged(t *testing.T) {
	mockLog := logmocks.NewMockLog()
	dial := LogFailedConnects(mockLog, func(ctx context.Context, _, _ string) (net.Conn, error) {
		trace := httptrace.ContextClientTrace(ctx)
		trace.ConnectDone("tcp", "192.0.2.1:443", fmt.Errorf("lost the IPv4/IPv6 race: %w", context.Canceled))
		trace.ConnectDone("tcp", "192.0.2.2:443", nil)
		return nil, errors.New("done")
	})

	_, _ = dial(context.Background(), "tcp", "example:443")

	assert.Empty(t, connectFailures(mockLog))
}

func TestLogFailedConnectsPassesNetworkAndAddress(t *testing.T) {
	var gotNetwork, gotAddr string
	dial := LogFailedConnects(logmocks.NewMockLog(), func(_ context.Context, network, addr string) (net.Conn, error) {
		gotNetwork, gotAddr = network, addr
		return nil, errors.New("done")
	})

	_, _ = dial(context.Background(), "tcp6", "example:443")

	assert.Equal(t, "tcp6", gotNetwork)
	assert.Equal(t, "example:443", gotAddr)
}

func TestFailedConnectLogsTheResolvedAddress(t *testing.T) {
	mockLog := logmocks.NewMockLog()
	dial := LogFailedConnects(mockLog, func(ctx context.Context, _, _ string) (net.Conn, error) {
		httptrace.ContextClientTrace(ctx).ConnectDone("tcp", "192.0.2.1:443", errors.New("refused"))
		return nil, errors.New("done")
	})

	_, _ = dial(context.Background(), "tcp", "example:443")

	failures := connectFailures(mockLog)
	if assert.Len(t, failures, 1) {
		assert.Equal(t, "192.0.2.1:443", failures[0][0], "the address that failed, not the dial target")
	}
}
