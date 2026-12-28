package model

import (
	"fmt"
	"slices"
	"strings"
)

// A cluster is a group of files that only make sense together (C2). One task sets it up: it writes the group's
// tests and, in every file, the agreed names, new ones with empty bodies (C6). The files are then written at the same
// time, each by a task of its own, and their work is gathered on the cluster's own branch (C8). A last task closes
// the group: the tests and one review of the whole, and one merge into the effort's branch (C9).

// The parts a task can have in its cluster.
const (
	PartSetup = "setup"
	PartFile  = "file"
	PartClose = "close"
	// PartRepair mends a group that is written but does not pass.
	PartRepair = "repair"
)

// JoinsCluster says whether the task's work is merged into its cluster's branch, not into the effort's.
func (t TaskDef) JoinsCluster() bool {
	return t.Part == PartSetup || t.Part == PartFile || t.Part == PartRepair
}

// WritesForCluster says whether a task writes the code of a group: a file of it, or a repair.
func (t TaskDef) WritesForCluster() bool {
	return t.Cluster != "" && (t.Part == PartFile || t.Part == PartRepair || t.WritesOnBranch())
}

// ClosesCluster says whether the task tests and reviews a finished group. Nobody writes for it.
func (t TaskDef) ClosesCluster() bool {
	return t.Cluster != "" && (t.Part == PartClose || t.ChecksOnBranch())
}

// cluster is one group of a plan while its waits are worked out.
type cluster struct {
	name  string
	setup string
	parts []TaskDef // in plan order, the setup task included
}

func (c *cluster) keys() []string {
	out := make([]string, len(c.parts))
	for i, p := range c.parts {
		out[i] = p.Key
	}
	return out
}

func (c *cluster) files() []string {
	var out []string
	for _, p := range c.parts {
		out = addNew(out, p.FilesTouched...)
	}
	return out
}

// clusterPlan is a plan's tasks by key and its groups by name.
type clusterPlan struct {
	tasks  map[string]TaskDef
	groups map[string]*cluster
}

func readClusters(defs []TaskDef) clusterPlan {
	p := clusterPlan{tasks: map[string]TaskDef{}, groups: map[string]*cluster{}}
	for _, d := range defs {
		p.tasks[d.Key] = d
		if d.Cluster == "" {
			continue
		}
		c := p.groups[d.Cluster]
		if c == nil {
			c = &cluster{name: d.Cluster}
			p.groups[d.Cluster] = c
		}
		c.parts = append(c.parts, d)
		if d.Part == PartSetup {
			c.setup = d.Key
		}
	}
	return p
}

// FormClusters gives every group of a plan its closing task and puts each wait where it belongs: a file waits
// only for its group's setup, what the group needs from outside is waited for by the setup, and a task outside
// waits for the whole group. Every group needs one setup task.
func FormClusters(defs []TaskDef) []TaskDef {
	p := readClusters(defs)
	if len(p.groups) == 0 {
		return defs
	}
	out := make([]TaskDef, 0, len(defs)+len(p.groups))
	for _, d := range defs {
		d.DependsOn = p.waitsOf(d)
		out = append(out, d)
		if c := p.groups[d.Cluster]; c != nil && c.parts[len(c.parts)-1].Key == d.Key {
			out = append(out, p.closing(c))
		}
	}
	return out
}

func (p clusterPlan) waitsOf(d TaskDef) []string {
	switch d.Part {
	case PartSetup:
		names, _ := p.outside(p.groups[d.Cluster])
		return names
	case PartFile:
		return p.waitsInside(d)
	}
	var out []string
	for _, key := range d.DependsOn {
		out = addNew(out, p.whole(key))
	}
	return out
}

// whole is the task to wait for when a task outside needs key: the end of its group, when it has one.
func (p clusterPlan) whole(key string) string {
	if name := p.tasks[key].Cluster; name != "" {
		return name
	}
	return key
}

// waitsInside are the setup task, and the parts of the same group that write the same file earlier (C7). The
// other parts are not waited for: their names are there from the start (C3).
func (p clusterPlan) waitsInside(d TaskDef) []string {
	out := []string{p.groups[d.Cluster].setup}
	for _, key := range d.DependsOn {
		other := p.tasks[key]
		if other.Cluster == d.Cluster && other.Part == PartFile && SharesFile(other.FilesTouched, d.FilesTouched) {
			out = addNew(out, key)
		}
	}
	return out
}

// outside is what a group needs from other tasks: what must be there before it is set up, and the other groups
// that must be closed before it is.
func (p clusterPlan) outside(c *cluster) (before, closed []string) {
	for _, d := range c.parts {
		for _, key := range d.DependsOn {
			other := p.groups[p.tasks[key].Cluster]
			switch {
			case other == c:
			case other == nil:
				before = addNew(before, key)
			case SharesFile(other.files(), c.files()):
				before = addNew(before, other.name)
			default:
				before = addNew(before, other.setup)
				closed = addNew(closed, other.name)
			}
		}
	}
	return before, closed
}

// closing is the task that ends a group.
func (p clusterPlan) closing(c *cluster) TaskDef {
	_, waits := p.outside(c)
	d := TaskDef{Key: c.name, Cluster: c.name, Part: PartClose, Title: "Test and review the group " + c.name,
		FilesTouched: c.files(), DependsOn: addNew(waits, c.keys()...)}
	var text strings.Builder
	fmt.Fprintf(&text, "The files of the group `%s` were written at the same time, each by a worker that saw only its own part. This is the finished group.\n\n", c.name)
	text.WriteString("Judge the files together: do they fit, does each do what it had to do, and would the tests fail if a requirement were not met?\n")
	for _, part := range c.parts {
		d.Toolchains = addNew(d.Toolchains, part.Toolchains...)
		if part.Part == PartFile {
			d.Acceptance = addNew(d.Acceptance, part.Acceptance...)
			fmt.Fprintf(&text, "\n### %s: %s\n\n%s\n", strings.Join(part.FilesTouched, ", "), part.Title, part.Prompt)
		}
	}
	d.Prompt = text.String()
	return d
}

// SharesFile says whether two file lists have a file in common.
func SharesFile(a, b []string) bool {
	for _, f := range a {
		if slices.Contains(b, f) {
			return true
		}
	}
	return false
}

// addNew appends the values that list does not have yet.
func addNew(list []string, values ...string) []string {
	for _, v := range values {
		if !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}
