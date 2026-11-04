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

package network_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/aws/amazon-ssm-agent/agent/network"
	"github.com/aws/amazon-ssm-agent/agent/network/networktest"
	"github.com/stretchr/testify/assert"
)

func TestConnectDeadlineIsGivenTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	connectAllowed := networktest.DialDeadline(t)
	mockLog := logmocks.NewMockLog()

	tr := network.WithDialTimeout(mockLog, network.GetDefaultTransport(mockLog, appconfig.DefaultConfig()), 3*time.Second)
	resp, err := (&http.Client{Transport: tr}).Get(server.URL)

	if assert.NoError(t, err) {
		resp.Body.Close()
	}
	assert.InDelta(t, 3, connectAllowed().Seconds(), 0.5)
	mockLog.AssertNotCalled(t, "Warnf")
	for _, c := range mockLog.Calls {
		assert.False(t, c.Method == "Debugf" && strings.HasPrefix(c.Arguments.String(0), "Connect to %s failed"), "a healthy connect logs no failure")
	}
}
