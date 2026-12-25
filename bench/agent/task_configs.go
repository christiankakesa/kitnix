// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
)

// Data: a question over many YAML files that refer to each other.

const configsPrompt = `deploy/ holds the Kubernetes manifests of a company, one folder for each namespace.

Write problems.csv with the header namespace,deployment,container,problem and one row for each problem of a container, in any order. The problems are:

- no-limit: the container has no memory limit.
- missing-key: an environment variable of the container is taken from a key of a ConfigMap, and the ConfigMap of that name in its namespace does not have that key. One row for each container, however many keys are missing.

Init containers count, too.`

type (
	container struct {
		name           string
		init           bool
		limit, cpuOnly bool
		env            []configRef
		flow           bool // written in braces
	}
	configRef struct{ config, key string }
	service   struct {
		namespace, name string
		containers      []container
	}
	configMap struct {
		namespace, name string
		keys            []string
	}
)

var configKeys = []string{"DB_HOST", "DB_NAME", "CACHE_URL", "LOG_LEVEL", "QUEUE", "REGION", "FEATURES", "TIMEOUT", "RETRIES", "BUCKET"}

// cluster makes the data, the same each time.
func cluster() (ss []service, cs []configMap) {
	rng := rand.New(rand.NewSource(20261226))
	keys := func(n int) []string {
		var ks []string
		for _, i := range rng.Perm(len(configKeys))[:n] {
			ks = append(ks, configKeys[i])
		}
		slices.Sort(ks)
		return ks
	}
	names := []string{"accounts", "audit", "exports", "gateway", "mailer", "pricing", "scheduler"}
	for _, ns := range []string{"finance", "logistics", "platform", "shop", "support", "web"} {
		// The same name in each namespace, with other keys.
		shared := configMap{ns, "shared", keys(6)}
		cs = append(cs, shared)
		for _, name := range names {
			own := configMap{ns, name + "-config", keys(5)}
			cs = append(cs, own)
			s := service{namespace: ns, name: name}
			for i := range 2 + rng.Intn(2) {
				c := container{name: []string{"app", "proxy", "migrate"}[i], init: i == 2, limit: rng.Intn(11) > 0, flow: rng.Intn(4) == 0}
				c.cpuOnly = !c.limit && rng.Intn(2) == 0
				for range 1 + rng.Intn(4) {
					m := own
					if rng.Intn(2) == 0 {
						m = shared
					}
					ref := configRef{m.name, m.keys[rng.Intn(len(m.keys))]}
					if rng.Intn(8) == 0 {
						ref.key = configKeys[rng.Intn(len(configKeys))] // it may be there, or not
					}
					if !slices.Contains(c.env, ref) {
						c.env = append(c.env, ref)
					}
				}
				s.containers = append(s.containers, c)
			}
			ss = append(ss, s)
		}
	}
	return ss, cs
}

func configsAnswer() string {
	ss, cs := cluster()
	has := map[string]bool{}
	for _, m := range cs {
		for _, k := range m.keys {
			has[m.namespace+"/"+m.name+"/"+k] = true
		}
	}
	var b strings.Builder
	b.WriteString("namespace,deployment,container,problem\n")
	for _, s := range ss {
		for _, c := range s.containers {
			row := s.namespace + "," + s.name + "," + c.name + ","
			if !c.limit {
				b.WriteString(row + "no-limit\n")
			}
			if slices.ContainsFunc(c.env, func(r configRef) bool { return !has[s.namespace+"/"+r.config+"/"+r.key] }) {
				b.WriteString(row + "missing-key\n")
			}
		}
	}
	return b.String()
}

func (m configMap) yaml() string {
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: %s\n  namespace: %s\ndata:\n", m.name, m.namespace)
	for _, k := range m.keys {
		fmt.Fprintf(&b, "  %s: %q\n", k, strings.ToLower(k)+"-of-"+m.namespace)
	}
	return b.String()
}

func (s service) yaml() string {
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: %s\n  namespace: %s\n  labels:\n    app: %[1]s\nspec:\n  replicas: 2\n  selector:\n    matchLabels:\n      app: %[1]s\n  template:\n    metadata:\n      labels:\n        app: %[1]s\n    spec:\n", s.name, s.namespace)
	for _, init := range []bool{true, false} {
		title := "      containers:\n"
		if init {
			title = "      initContainers:\n"
		}
		for _, c := range s.containers {
			if c.init != init {
				continue
			}
			b.WriteString(title)
			title = ""
			c.yaml(&b, s)
		}
	}
	fmt.Fprintf(&b, "---\napiVersion: v1\nkind: Service\nmetadata:\n  name: %s\n  namespace: %s\nspec:\n  selector:\n    app: %[1]s\n  ports:\n    - port: 80\n      targetPort: 8080\n", s.name, s.namespace)
	return b.String()
}

func (c container) yaml(b *strings.Builder, s service) {
	fmt.Fprintf(b, "        - name: %s\n          image: registry.example.com/%s/%s-%[1]s:1.4.2\n          env:\n            - name: PORT\n              value: \"8080\"\n", c.name, s.namespace, s.name)
	for i, r := range c.env {
		if c.flow {
			fmt.Fprintf(b, "            - {name: SETTING_%d, valueFrom: {configMapKeyRef: {name: %s, key: %s}}}\n", i+1, r.config, r.key)
		} else {
			fmt.Fprintf(b, "            - name: SETTING_%d\n              valueFrom:\n                configMapKeyRef:\n                  name: %s\n                  key: %s\n", i+1, r.config, r.key)
		}
	}
	fmt.Fprintf(b, "            - name: TOKEN\n              valueFrom:\n                secretKeyRef:\n                  name: %s-token\n                  key: token\n", s.name)
	b.WriteString("          resources:\n")
	switch {
	case c.flow && c.limit:
		b.WriteString("            requests: {cpu: 50m, memory: 128Mi}\n            limits: {cpu: 500m, memory: 256Mi}\n")
	case c.limit:
		b.WriteString("            requests:\n              cpu: 100m\n              memory: 128Mi\n            limits:\n              memory: 512Mi\n")
	case c.cpuOnly:
		b.WriteString("            requests:\n              cpu: 100m\n              memory: 128Mi\n            limits:\n              cpu: 500m\n")
	default:
		b.WriteString("            requests:\n              cpu: 100m\n              memory: 128Mi\n")
	}
}

// configsFiles puts the config of a service into its file or, for every third,
// into one of its own.
func configsFiles() map[string]string {
	ss, cs := cluster()
	files := map[string]string{}
	for _, s := range ss {
		files["deploy/"+s.namespace+"/"+s.name+".yaml"] = s.yaml()
	}
	for i, m := range cs {
		name, own := strings.CutSuffix(m.name, "-config")
		path := "deploy/" + m.namespace + "/" + name + ".yaml"
		if own && i%3 > 0 {
			files[path] += "---\n" + m.yaml()
		} else {
			files["deploy/"+m.namespace+"/"+m.name+".yaml"] = m.yaml()
		}
	}
	return files
}

func configsSetup(_ context.Context, dir string) error { return writeFiles(dir, configsFiles()) }

func configsCheck(_ context.Context, dir string) error {
	rows, err := readCSV(dir, "problems.csv", "namespace,deployment,container,problem")
	if err != nil {
		return err
	}
	var got []string
	for _, r := range rows {
		got = append(got, strings.Join(r, ","))
	}
	return sameSet(got, strings.Split(strings.TrimSpace(configsAnswer()), "\n")[1:])
}

// sameSet compares lines in any order.
func sameSet(got, want []string) error {
	var errs []error
	for _, s := range want {
		if !slices.Contains(got, s) {
			errs = append(errs, fmt.Errorf("%q is missing", s))
		}
	}
	for i, s := range got {
		if !slices.Contains(want, s) || slices.Contains(got[:i], s) {
			errs = append(errs, fmt.Errorf("%q is one too many", s))
		}
	}
	if len(errs) > 3 {
		errs = append(errs[:3], fmt.Errorf("and %d more", len(errs)-3))
	}
	return errors.Join(errs...)
}
