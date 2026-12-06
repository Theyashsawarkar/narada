package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A call that finished is never reported as given up on: its own end
// cancels its context too, and the answer must win (an agent told a send
// was given up on might send it again).
func TestFinishedCallIsNeverGivenUp(t *testing.T) {
	old := CallTimeout
	CallTimeout = 1 << 40 // far away: only the call's own end can cancel it
	defer func() { CallTimeout = old }()
	next := func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		return text("Sent."), nil
	}
	h := callTimeouts(nil)(next)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "whatsapp_send"}}
	for i := 0; i < 20000; i++ {
		r, err := h(context.Background(), "tools/call", req)
		if err != nil {
			t.Fatal(err)
		}
		if res, ok := r.(*mcp.CallToolResult); ok && res.IsError {
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok && strings.Contains(tc.Text, "given up") {
					t.Fatalf("call %d: a finished send was reported given up on", i)
				}
			}
		}
	}
}
