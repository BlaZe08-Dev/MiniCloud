package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// stdin is where `mc admin node approve` reads the owner's confirmation; a test seam.
var stdin io.Reader = os.Stdin

// maxEnrollExpiry is storage.MaxEnrollTokenExpiry; the coordinator enforces it too.
const maxEnrollExpiry = 24 * time.Hour

type nodeCredView struct {
	Serial      string `json:"serial"`
	Fingerprint string `json:"fingerprint_sha256"`
	State       string `json:"state"`
	NotAfter    string `json:"not_after"`
	RevokedAt   any    `json:"revoked_at"`
}

type nodeView struct {
	NodeID      string         `json:"node_id"`
	DisplayName string         `json:"display_name"`
	State       string         `json:"state"`
	Credentials []nodeCredView `json:"credentials"`
}

func listNodes() ([]nodeView, error) {
	out, err := adminDo("GET", "/v1/admin/nodes/credentials", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Nodes []nodeView `json:"nodes"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("unexpected reply from the coordinator")
	}
	return res.Nodes, nil
}

// adminEnrollTokenCreate prints the enrollment token once, alone on stdout (ADR-0025 Section 6.2 step 1).
func adminEnrollTokenCreate(args []string) error {
	fs := flag.NewFlagSet("admin enroll-token create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	node := fs.String("node", "", "bind the token to this node ID (re-key, Section 6.3)")
	expires := fs.Duration("expires", time.Hour, "token lifetime, at most 24h")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("bad arguments\n%s", adminUsage)
	}
	if *expires <= 0 || *expires > maxEnrollExpiry {
		return fmt.Errorf("--expires must be above 0 and at most 24h")
	}
	req := map[string]any{"expires": expires.String()}
	if *node != "" {
		req["node_id"] = *node
	}
	out, err := adminDo("POST", "/v1/admin/enroll-tokens", req)
	if err != nil {
		return err
	}
	var res struct {
		ID        string `json:"id"`
		ExpiresAt string `json:"expires_at"`
		Token     string `json:"token"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Token == "" {
		return fmt.Errorf("unexpected reply from the coordinator")
	}
	fmt.Fprintf(stderr, "enrollment token %s, single use, expires %s; shown once, give it to the node in a 0600 file\n",
		sanitize(res.ID), sanitize(res.ExpiresAt))
	fmt.Fprintln(stdout, res.Token)
	return nil
}

func adminNodeList() error {
	nodes, err := listNodes()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NODE\tNAME\tSTATE\tSERIAL\tCRED_STATE\tFINGERPRINT\tNOT_AFTER\tREVOKED")
	for _, n := range nodes {
		for _, c := range n.Credentials {
			fmt.Fprintln(w, strings.Join([]string{sanitize(n.NodeID), sanitize(n.DisplayName), sanitize(n.State), sanitize(c.Serial),
				sanitize(c.State), sanitize(c.Fingerprint), sanitize(c.NotAfter), sanitize(fmt.Sprint(orDash(c.RevokedAt)))}, "\t"))
		}
	}
	return w.Flush()
}

// adminNodeApprove is Section 6.2 step 7: it shows the pending credential's fingerprint and the node's
// display name, asks the owner to compare it with the fingerprint the worker printed, and sends that
// fingerprint, so a credential that changed after it was shown is refused (409 NODE_NOT_PENDING).
func adminNodeApprove(args []string) error {
	fs := flag.NewFlagSet("admin node approve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	yes := fs.Bool("yes", false, "do not ask; approve the fingerprint given with --fingerprint")
	want := fs.String("fingerprint", "", "the fingerprint the worker printed (sha256:...)")
	if len(args) < 1 || !validID(args[0]) {
		return fmt.Errorf("exactly one node id is required\n%s", adminUsage)
	}
	id := args[0]
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("bad arguments\n%s", adminUsage)
	}
	if *yes && *want == "" {
		return fmt.Errorf("--yes needs --fingerprint")
	}
	nodes, err := listNodes()
	if err != nil {
		return err
	}
	var pending []nodeCredView
	var name string
	for _, n := range nodes {
		if n.NodeID != id {
			continue
		}
		name = n.DisplayName
		for _, c := range n.Credentials {
			if c.State == "pending" && c.RevokedAt == nil {
				pending = append(pending, c)
			}
		}
	}
	if len(pending) != 1 {
		return fmt.Errorf("node %s has %d pending credentials; nothing to approve", id, len(pending))
	}
	fp := pending[0].Fingerprint
	if *want != "" && *want != fp {
		return fmt.Errorf("the pending credential's fingerprint is %s, not %s; not approved", sanitize(fp), sanitize(*want))
	}
	if !*yes {
		fmt.Fprintf(stderr, "node %s (%s)\ncertificate fingerprint %s\nApprove only if this is the fingerprint the worker printed. Approve? [y/N] ",
			id, sanitize(name), sanitize(fp))
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return fmt.Errorf("not approved")
		}
	}
	if _, err := adminDo("POST", "/v1/admin/nodes/"+id+"/approve", map[string]string{"fingerprint_sha256": fp}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "node approved: %s %s\n", id, sanitize(fp))
	return nil
}
