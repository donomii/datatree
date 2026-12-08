package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"datahumper/drivers_go/driverlib"
	urldriver "datahumper/drivers_go/url_driver"
)

const tuiPathPrefix = "dt:/"

type tuiPathStep struct {
	name   string
	nth    int
	driver string
}

type tuiStartPath struct {
	root      string
	pinnedURL string
	steps     []tuiPathStep
	plain     bool
	s3        *url.URL
}

func cursorTUIPath(state *TUIState) string {
	steps := []tuiPathStep{}
	for node := getSelectedNode(state); node != nil; node = findNodeByID(state.rootNodes, node.ParentID) {
		siblings := state.rootNodes
		if parent := findNodeByID(state.rootNodes, node.ParentID); parent != nil {
			siblings = parent.Children
		}
		step := tuiPathStep{name: node.Name, driver: node.ViewDriver}
		for _, sibling := range siblings {
			if sibling == node {
				break
			} else if sibling.Name == step.name {
				step.nth++
			}
		}
		steps = append(steps, step)
	}
	slices.Reverse(steps)
	params := url.Values{}
	if state.pathRoot != "" {
		params.Set("root", state.pathRoot)
	} else if len(steps) > 0 && state.store != nil && steps[0].name == state.store.pinnedURL && state.store.pinnedURL != "" {
		params.Set("pin", state.store.pinnedURL)
	}
	names := make([]string, len(steps))
	for i, step := range steps {
		names[i] = url.PathEscape(step.name)
		index := strconv.Itoa(i + 1)
		if step.nth > 0 {
			params.Set("n"+index, strconv.Itoa(step.nth))
		}
		if step.driver != "" && i+1 < len(steps) {
			params.Set("f"+index, step.driver)
		}
	}
	path := tuiPathPrefix + strings.Join(names, "/")
	if len(params) != 0 {
		path += "?" + params.Encode()
	}
	return path
}

func parseTUIPath(raw string) (tuiStartPath, error) {
	path, query, _ := strings.Cut(strings.TrimPrefix(raw, tuiPathPrefix), "?")
	params, err := url.ParseQuery(query)
	if err != nil {
		return tuiStartPath{}, fmt.Errorf("invalid dt path query: %w", err)
	}
	target := tuiStartPath{root: params.Get("root")}
	if params.Has("pin") {
		if target.root != "" {
			return tuiStartPath{}, fmt.Errorf("dt path cannot combine directory or HTTP root %q with pinned URL %q", target.root, params.Get("pin"))
		}
		_, target.pinnedURL, err = parsePinArgs([]string{"-pin", params.Get("pin")})
		if err != nil {
			return tuiStartPath{}, err
		}
	}
	if path == "" {
		return target, nil
	}
	for i, name := range strings.Split(path, "/") {
		decoded, err := url.PathUnescape(name)
		if err != nil {
			return tuiStartPath{}, fmt.Errorf("invalid dt path component %q: %w", name, err)
		}
		index := strconv.Itoa(i + 1)
		step := tuiPathStep{name: decoded, driver: params.Get("f" + index)}
		if ordinal := params.Get("n" + index); ordinal != "" {
			value, err := strconv.Atoi(ordinal)
			if err != nil || value < 0 {
				return tuiStartPath{}, fmt.Errorf("invalid occurrence %q for dt path component %q", ordinal, decoded)
			}
			step.nth = value
		}
		target.steps = append(target.steps, step)
	}
	return target, nil
}

func prepareTUIPath(args []string) (tuiStartPath, error) {
	args, pinnedURL, err := parsePinArgs(args)
	if err != nil || pinnedURL != "" {
		return tuiStartPath{pinnedURL: pinnedURL}, err
	}
	switch len(args) {
	case 0:
		return tuiStartPath{}, nil
	case 1:
		if strings.HasPrefix(args[0], tuiPathPrefix) {
			return parseTUIPath(args[0])
		}
	default:
		return tuiStartPath{}, fmt.Errorf("dt expects at most one startup path, got %d", len(args))
	}
	raw := args[0]
	target := tuiStartPath{plain: true}
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		parsed, err := urldriver.ValidateURL(raw)
		if err != nil {
			return target, err
		}
		target.root = parsed.String()
		return target, nil
	case strings.HasPrefix(lower, "s3://"), strings.HasPrefix(lower, "k8s://"):
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			return target, fmt.Errorf("invalid dt startup URL %q: expected a host and optional path: %v", raw, err)
		}
		if strings.EqualFold(parsed.Scheme, "s3") {
			target.s3 = parsed
		} else {
			target.steps = append(target.steps, tuiPathStep{name: "kubernetes"}, tuiPathStep{name: parsed.Host})
		}
		target.steps = append(target.steps, tuiPlainSteps(strings.Trim(parsed.Path, "/"), "/")...)
		return target, nil
	case strings.HasPrefix(lower, "file://"):
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Host != "" && parsed.Host != "localhost") || parsed.Path == "" {
			return target, fmt.Errorf("invalid local file URL %q: %v", raw, err)
		}
		raw = parsed.Path
	}
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return target, err
	}
	root, ok := resolveExistingAncestorDirectory(absolute)
	if !ok {
		return target, fmt.Errorf("no readable parent directory for %q", absolute)
	}
	target.root = root
	if root != absolute {
		relative, err := filepath.Rel(root, absolute)
		if err != nil {
			return target, err
		}
		target.steps = tuiPlainSteps(relative, string(filepath.Separator))
	}
	return target, nil
}

func tuiPlainSteps(path, separator string) []tuiPathStep {
	var result []tuiPathStep
	for _, name := range strings.Split(path, separator) {
		if name != "" {
			result = append(result, tuiPathStep{name: name})
		}
	}
	return result
}

func loadTUIPathRoot(store *Store, root string) ([]Resource, error) {
	switch {
	case urldriver.IsHTTPURL(root):
		parsed, err := urldriver.ValidateURL(root)
		if err != nil {
			return nil, err
		}
		fetched, err := urldriver.FetchURL(parsed.String(), store.maxUploadBytes, urldriver.ResolveTimeout())
		if err != nil {
			return nil, err
		}
		id, err := store.putBlob(fetched.Body)
		if err != nil {
			return nil, err
		}
		driver, err := selectOpenURLDriver("auto_driver", fetched.Kind)
		if err != nil {
			return nil, err
		}
		return store.loadDriverForBlob(driver, id)
	case root == "":
		return store.loadRootDriver()
	case !filepath.IsAbs(root):
		return nil, fmt.Errorf("dt path root must be an absolute directory or an HTTP URL: %q", root)
	default:
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("expected an existing dt root directory %q: %v", root, err)
		}
		store.rootDirectory = root
		return store.loadRootDriver()
	}
}

func addExplicitTUIFile(store *Store, roots []*TUINode, target tuiStartPath) []*TUINode {
	if len(target.steps) == 0 || !filepath.IsAbs(target.root) {
		return roots
	}
	step := target.steps[0]
	if step.nth != 0 || filepath.Base(step.name) != step.name || matchTUINode(roots, step.name, 0) != nil {
		return roots
	}
	path := filepath.Join(target.root, step.name)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || !driverlib.InsideBase(target.root, path) {
		return roots
	}
	kind := driverlib.KindForName(step.name)
	handle := store.addHandle(ChildHandle{Name: step.name, ChildName: step.name, Kind: kind, Size: info.Size(), DriverName: "root_driver"})
	return append(roots, buildTUINodesFromResources([]Resource{{Name: step.name, Kind: kind, Size: info.Size(), Handle: handle, Readable: true}}, "")...)
}

func walkTUIPath(ctx context.Context, store *Store, roots []*TUINode, target tuiStartPath) (*TUINode, error) {
	steps := target.steps
	siblings := roots
	var last *TUINode
	if target.s3 != nil {
		var err error
		last, err = openTUIS3Bucket(ctx, store, roots, target.s3)
		switch {
		case err != nil || len(steps) == 0:
			return last, err
		default:
			siblings, err = expandTUIPathNode(ctx, store, last, "")
			if err != nil {
				return last, err
			}
		}
	}
	for len(steps) > 0 {
		if err := ctx.Err(); err != nil {
			return last, err
		}
		step := steps[0]
		node, count := matchTUIPathStep(siblings, steps, target.plain)
		if node == nil && target.plain {
			for page := 0; page < 200 && node == nil; page++ {
				next := matchTUINode(siblings, "[next page]", 0)
				if next == nil {
					break
				}
				var err error
				siblings, err = expandTUIPathNode(ctx, store, next, "")
				if err != nil {
					return last, err
				}
				node, count = matchTUIPathStep(siblings, steps, true)
			}
		}
		if node == nil {
			return last, fmt.Errorf("dt path component %q not found", step.name)
		}
		last = node
		steps = steps[count:]
		if len(steps) != 0 {
			var err error
			siblings, err = expandTUIPathNode(ctx, store, node, step.driver)
			if err != nil {
				return last, err
			}
		}
	}
	return last, nil
}

func matchTUIPathStep(nodes []*TUINode, steps []tuiPathStep, plain bool) (*TUINode, int) {
	name := steps[0].name
	if node := matchTUINode(nodes, name, steps[0].nth); node != nil || !plain {
		return node, 1
	}
	for i, step := range steps[1:] {
		name += "/" + step.name
		if node := matchTUINode(nodes, name, 0); node != nil {
			return node, i + 2
		}
	}
	return nil, 1
}

func matchTUINode(nodes []*TUINode, name string, nth int) *TUINode {
	for _, node := range nodes {
		switch {
		case node.Name == name && nth == 0:
			return node
		case node.Name == name:
			nth--
		}
	}
	return nil
}

func expandTUIPathNode(ctx context.Context, store *Store, node *TUINode, override string) ([]*TUINode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	driver, expandable := driverForKind(node.Kind)
	switch {
	case override != "" && isUploadDriver(override):
		driver, expandable = override, true
	case override != "":
		return nil, fmt.Errorf("invalid dt path filter %q", override)
	}
	if !expandable || node.Handle.Hid == "" {
		return nil, fmt.Errorf("dt path cannot expand %q", node.Name)
	}
	resources, err := store.loadDriverForHandle(driver, node.Handle)
	if err != nil {
		return nil, fmt.Errorf("expanding %q: %w", node.Name, err)
	}
	node.Children = buildTUIChildren(node, resources)
	node.Expanded = true
	node.ViewDriver = override
	return node.Children, nil
}

func openTUIS3Bucket(ctx context.Context, store *Store, roots []*TUINode, target *url.URL) (*TUINode, error) {
	root := matchTUINode(roots, "aws", 0)
	if root == nil {
		return nil, fmt.Errorf("AWS browsing is unavailable")
	}
	profiles, err := expandTUIPathNode(ctx, store, root, "")
	if err != nil {
		return root, err
	}
	profileName := target.Query().Get("profile")
	switch {
	case profileName != "":
	case target.User != nil:
		profileName = target.User.Username()
	default:
		profileName = "default"
	}
	profile := matchTUINode(profiles, profileName, 0)
	if profile == nil {
		return root, fmt.Errorf("AWS profile %q not found", profileName)
	}
	children, err := expandTUIPathNode(ctx, store, profile, "")
	if err != nil {
		return profile, err
	}
	region := target.Query().Get("region")
	if region == "" {
		region = "us-east-1"
		for _, node := range children {
			if value, ok := strings.CutPrefix(node.Name, "region: "); ok && value != "" {
				region = value
				break
			}
		}
	}
	last := profile
	for _, name := range []string{"[regions and resources]", region, "[service catalog]", "S3 buckets"} {
		node := matchTUINode(children, name, 0)
		if node == nil && name == region {
			for _, candidate := range children {
				if strings.HasPrefix(candidate.Name, region+" ") {
					node = candidate
					break
				}
			}
		}
		if node == nil {
			return last, fmt.Errorf("S3 path component %q not found", name)
		}
		last = node
		children, err = expandTUIPathNode(ctx, store, node, "")
		if err != nil {
			return last, err
		}
	}
	for page := 0; page < 200; page++ {
		if bucket := matchTUINode(children, target.Host, 0); bucket != nil {
			return bucket, nil
		}
		next := matchTUINode(children, "[next page]", 0)
		if next == nil {
			break
		}
		last = next
		children, err = expandTUIPathNode(ctx, store, next, "")
		if err != nil {
			return last, err
		}
	}
	return last, fmt.Errorf("S3 bucket %q not found in %s/%s", target.Host, profileName, region)
}
