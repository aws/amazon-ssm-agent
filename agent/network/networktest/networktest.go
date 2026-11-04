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

// Package networktest lets tests observe the connect deadline of the network package's bounded dialers.
package networktest

import (
	"context"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/network"
)

// DialDeadline makes dialers built after this call record their connect deadline. The returned func gives how
// long the last connect was allowed, measured from this call (0 if unbounded). It is undone when the test ends.
func DialDeadline(t testing.TB) func() time.Duration {
	var mu sync.Mutex
	var deadline time.Time
	start := time.Now()
	network.DialControl = func(ctx context.Context, _, _ string, _ syscall.RawConn) error {
		mu.Lock()
		defer mu.Unlock()
		deadline, _ = ctx.Deadline()
		return nil
	}
	t.Cleanup(func() { network.DialControl = nil })
	return func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		if deadline.IsZero() {
			return 0
		}
		return deadline.Sub(start)
	}
}
