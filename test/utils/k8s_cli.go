/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"
)

// --- K8SClient interface ---
type K8SUtils interface {
	// Utility functions
	RemoveWhitespace(str string) string
	GetNonEmptyLines(output string) []string
	MinimizeOutput(s string) string
}

// --- K8SClient interface ---
type K8SClient interface {
	K8SUtils
	// Entry functions
	Create(resource, name string) *k8SCli
	Apply(resource, name string) *k8SCli
	Replace(resource, name string) *k8SCli
	Delete(resource, name string) *k8SCli
	Get(resource, name string) *k8SCli
	Describe(resource, name string) *k8SCli
	GetResource(obj any, name string) *k8SCli
	Wait(resource, name string) *k8SCli
	// Configuration functions
	WithSelector(selectors ...string) *k8SCli
	For(condition string) *k8SCli
	WithTimeout(timeout time.Duration) *k8SCli
	ShowAll() *k8SCli
	WithFormat(format ...string) *k8SCli
	InNamespace(namespace string) *k8SCli
	InAllNamespaces() *k8SCli
	UseCluster(cluster string) *k8SCli
	UseContext(context string) *k8SCli
	// Execute the command
	Do() (*k8SCliOutput, error)
}

// --- K8SCliOutput interface ---
type K8SCliOutput interface {
	K8SUtils
	// Output functions
	Bytes() []byte
	String() string
	Object(obj any) error
}

// --- K8SPortforward interface ---
type K8SPortforward interface {
	K8SUtils
	Start() *k8SPortforward
	Stop() *k8SPortforward
}

// --- K8SPortforward structure ---
type k8SPortforward struct {
	utils        k8SUtilities
	resourceName string
	namespace    string
	localPort    int
	remotePort   int
	cmd          *exec.Cmd
}

// --- k8SClientWrapper structure ---
type k8SClientWrapper struct {
	utils     k8SUtilities
	client    client.Client
	namespace string
	timeout   time.Duration
}

// --- K8SCliOutput structure ---
type k8SCliOutput struct {
	utils  k8SUtilities
	format string
	output []byte
}

type k8SCli struct {
	utils   k8SUtilities
	format  string
	args    map[string]string
	_errors []error
	output  []byte
}

type k8SUtilities struct {
	log logr.Logger
}

// --- k8SClientWrapper constructor ---
func NewK8SClientWrapper(c client.Client, namespace string) *k8SClientWrapper {
	return &k8SClientWrapper{
		client:    c,
		namespace: namespace,
		timeout:   30 * time.Second,
		utils: k8SUtilities{
			log: logf.Log.WithName("k8s-client-wrapper"),
		},
	}
}

// --- k8SPortforward constructor ---
func NewK8SPortforward(resourceName string, namespace string, localPort int, remotePort int) *k8SPortforward {
	return &k8SPortforward{
		resourceName: resourceName,
		namespace:    namespace,
		localPort:    localPort,
		remotePort:   remotePort,
		utils: k8SUtilities{
			log: logf.Log.WithName("k8s-portforward"),
		},
	}
}

// --- k8SCli constructor ---
func NewK8SCli() *k8SCli {
	return &k8SCli{
		format: "json",
		args:   map[string]string{},
		utils: k8SUtilities{
			log: logf.Log.WithName("k8s-cli"),
		},
	}
}

// --- k8SPortforward implementation ---
func (p *k8SPortforward) Start() *k8SPortforward {
	p.cmd = exec.Command("kubectl", "port-forward",
		"--namespace", p.namespace,
		p.resourceName,
		fmt.Sprintf("%d:%d", p.localPort, p.remotePort),
	)
	p.cmd.Stdout = os.Stdout
	p.cmd.Stderr = os.Stderr
	p.utils.log.Info(fmt.Sprintf("running: %s", strings.Join(p.cmd.Args, " ")))

	err := p.cmd.Start()
	if err != nil {
		p.utils.log.Error(err, "failed to start port-forward")
	}
	p.utils.log.Info("Started port-forward", "pid", p.cmd.Process.Pid)
	go func() {
		if err := p.cmd.Wait(); err != nil {
			p.utils.log.Error(err, "command finished with error")
		}
	}()

	return p
}

func (p *k8SPortforward) Stop() *k8SPortforward {
	if p.cmd == nil || p.cmd.Process == nil {
		p.utils.log.Info("Port-forward is not running")
		return p
	}
	if p.cmd.ProcessState != nil && p.cmd.ProcessState.Exited() {
		p.utils.log.Info("Port-forward is not running")
		return p
	}
	if err := p.cmd.Cancel(); err != nil {
		p.utils.log.Error(err, "cancel command failed")
	}
	p.utils.log.Info("Stopped port-forward", "pid", p.cmd.Process.Pid)
	return p
}

func (k *k8SPortforward) RemoveWhitespace(str string) string {
	return k.utils.RemoveWhitespace(str)
}

func (k *k8SPortforward) MinimizeOutput(str string) string {
	return k.utils.MinimizeOutput(str)
}

func (k *k8SPortforward) GetNonEmptyLines(output string) []string {
	return k.utils.GetNonEmptyLines(output)
}

// --- k8SCli implementation ---

func (k *k8SCli) Create(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = map[string]string{
		"__action": "create",
	}
	if name == "" {
		path, err := k.getFilePath(resource)
		if err != nil {
			r._errors = append(k._errors, err)
			return r
		}
		r.args["--filename"] = path
		return r
	}

	// So we get 'em in correct order
	r.args[resource] = name
	//r.args[resource] = ""
	//r.args[name] = ""
	return r
}

func (k *k8SCli) Apply(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = map[string]string{
		"__action": "apply",
	}
	if name == "" {
		path, err := k.getFilePath(resource)
		if err != nil {
			r._errors = append(k._errors, err)
			return r
		}
		r.args["--filename"] = path
		return r
	}

	// So we get 'em in correct order
	r.args[resource] = name
	//r.args[resource] = ""
	//r.args[name] = ""
	return r
}

func (k *k8SCli) Replace(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = map[string]string{
		"__action": "replace",
	}
	if name == "" {
		path, err := k.getFilePath(resource)
		if err != nil {
			r._errors = append(k._errors, err)
			return r
		}
		r.args["--filename"] = path
		return r
	}

	// So we get 'em in correct order
	r.args[resource] = name
	//r.args[resource] = ""
	//r.args[name] = ""
	return r
}

func (k *k8SCli) Delete(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = map[string]string{
		"__action": "delete",
	}
	if name == "" {
		path, err := k.getFilePath(resource)
		if err != nil {
			r._errors = append(k._errors, err)
			return r
		}
		r.args["--filename"] = path
		return r
	}

	// So we get 'em in correct order
	r.args[resource] = name
	//r.args[resource] = ""
	//r.args[name] = ""
	return r
}

func (k *k8SCli) Get(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = r.getResourceName("get", resource, name)
	return r
}

func (k *k8SCli) Describe(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = r.getResourceName("describe", resource, name)
	return r
}

func (k *k8SCli) Wait(resource, name string) *k8SCli {
	r := NewK8SCli()
	r.args = r.getResourceName("wait", resource, name)
	return r
}

func (k *k8SCli) GetResource(obj any, name string) *k8SCli {
	resource := k.getTypeAsResource(obj)
	r := NewK8SCli()
	r.args = r.getResourceName("get", resource, name)
	return r
}

// Helper to get resource and name in correct order
func (k *k8SCli) WithFormat(format ...string) *k8SCli {
	switch format[0] {
	case "yaml", "json", "jsonpath":
		// valid formats
	default:
		k._errors = append(k._errors, fmt.Errorf("unsupported format: %s", format))
		return k
	}
	argument := format[0]
	if len(format) > 1 {
		arg := strings.TrimSpace(strings.Join(format[1:], "}{"))
		argument += "=\"{" + arg + "}\""
	}

	k.format = argument
	return k
}

func (k *k8SCli) WithSelector(selectors ...string) *k8SCli {
	l := len(selectors)
	if l%2 != 0 {
		k._errors = append(k._errors, fmt.Errorf("invalid number of selectors: %d. (it must be divisable by 2)", l))
		return k
	}
	paired := make([]string, l/2)
	for i := 0; i < l; i += 2 {
		paired[i/2] = fmt.Sprintf("%s=%s", selectors[i], selectors[i+1])
	}
	//k.args["-l"] = "'" + strings.Join(paired, ",") + "'"
	//k.args["--selector"] = "'" + strings.Join(paired, ",") + "'"
	k.args["--selector"] = strings.Join(paired, ",")
	return k
}

func (k *k8SCli) For(condition string) *k8SCli {
	if k.args["__action"] != "wait" {
		k._errors = append(k._errors, fmt.Errorf("timeout can only be set for 'wait' action"))
		return k
	}
	//k.args["--for="+condition] = ""
	k.args["--for"] = condition
	return k
}

func (k *k8SCli) WithTimeout(timeout time.Duration) *k8SCli {
	if k.args["__action"] != "wait" {
		k._errors = append(k._errors, fmt.Errorf("timeout can only be set for 'wait' action"))
		return k
	}
	//k.args["--timeout="+timeout.String()] = ""
	k.args["--timeout"] = timeout.String()
	return k
}

func (k *k8SCli) ShowAll() *k8SCli {
	k.args["--all"] = "true"
	return k
}

func (k *k8SCli) InNamespace(namespace string) *k8SCli {
	//k.args["-n"] = namespace
	k.args["--namespace"] = namespace
	return k
}

func (k *k8SCli) InAllNamespaces() *k8SCli {
	k.args["-A"] = ""
	return k
}

func (k *k8SCli) UseCluster(cluster string) *k8SCli {
	k.args["--cluster"] = cluster
	return k
}

func (k *k8SCli) UseContext(context string) *k8SCli {
	k.args["--context"] = context
	return k
}

func (k *k8SCli) RemoveWhitespace(str string) string {
	return k.utils.RemoveWhitespace(str)
}

func (k *k8SCli) MinimizeOutput(str string) string {
	return k.utils.MinimizeOutput(str)
}

func (k *k8SCli) GetNonEmptyLines(output string) []string {
	return k.utils.GetNonEmptyLines(output)
}

func (k *k8SCli) Do() (*k8SCliOutput, error) {
	if len(k._errors) > 0 {
		return nil, fmt.Errorf("encountered errors: %v", k._errors)
	}
	if len(k.args) == 0 {
		return nil, fmt.Errorf("no command to execute")
	}
	k.output = []byte{}
	cmd := exec.Command("kubectl", k.buildArguments()...)
	output, err := k.executeCommand(cmd)

	if err != nil {
		k.utils.log.Error(
			err,
			"failed to execute command",
			"command", strings.Join(cmd.Args, " "),
			//"output", strings.Trim(string(output), " \n\t"),
			"output", k.utils.MinimizeOutput(string(output)),
		)
		return nil, fmt.Errorf("failed to execute command: %v", err)
	}
	k.utils.log.Info(
		"Command executed successfully",
		"command", strings.Join(cmd.Args, " "),
		// Disable since it is a very verbose output
		//"output", strings.Trim(string(output), " \n\t"),
		//"output", k.minimizeOutput(string(output)),
	)
	// Reset args after execution
	k.args = map[string]string{}
	o := &k8SCliOutput{
		format: k.format,
		output: output,
		utils: k8SUtilities{
			log: k.utils.log,
		},
	}
	return o, nil
}

func (k *k8SCli) Portforward(resource, name string, localPort, remotePort int) *k8SPortforward {
	p := NewK8SPortforward(resource+"/"+name, k.args["--namespace"], localPort, remotePort)
	return p
}

func (k *k8SCli) getType(myvar any) (res string) {
	t := reflect.TypeOf(myvar)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
		res += "*"
	}
	return res + t.Name()
}

func (k *k8SCli) getTypeAsResource(myvar any) string {
	name := k.getType(myvar)
	name = strings.ReplaceAll(name, "*", "")
	name = strings.ToLower(name)
	return name
}

func (k *k8SCli) getFilePath(path string) (string, error) {
	if strings.Contains(path, "://") {
		return path, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return absPath, nil
}

func (k *k8SCli) buildArguments() []string {
	var args = []string{
		k.args["__action"],
	}
	/*
		esc := func(s string) string {
			if strings.ContainsAny(s, " \t\n\"'`$\\") {
				var b strings.Builder
				b.WriteRune('"')
				for _, r := range s {
					if r == '"' || r == '\\' || r == '$' || r == '`' {
						b.WriteRune('\\')
					}
					if unicode.IsControl(r) {
						// replace control characters with a space
						b.WriteRune(' ')
					} else {
						b.WriteRune(r)
					}
				}
				b.WriteRune('"')
				return b.String()
			}
			return s
		}
	*/
	for key, value := range k.args {
		if strings.HasPrefix(key, "__") {
			continue
		} else if strings.HasPrefix(key, "--") {
			if value != "" {
				args = append(args, fmt.Sprintf("%s=%s", key, value))
			} else {
				args = append(args, key)
			}
		} else if strings.HasPrefix(key, "-") {
			if value != "" {
				args = append(args, fmt.Sprintf("%s %s", key, value))
			} else {
				args = append(args, key)
			}
		} else {
			args = append(args, key)
			if value != "" {
				args = append(args, value)
			}
		}
	}
	if k.format != "" && k.args["__action"] == "get" {
		args = append(args, "-o", k.format)
	}
	k.utils.log.V(1).Info("Command arguments", "args", args)

	return args
}

func (k *k8SCli) getResourceName(action, resource, name string) map[string]string {
	resourceName := strings.ToLower(resource)
	if name != "" {
		resourceName += "/" + strings.ToLower(name)
	}
	return map[string]string{
		"__action":   action,
		resourceName: "",
		//resource:   "",
		//name:       "",
	}

}

func (k *k8SCli) executeCommand(cmd *exec.Cmd) ([]byte, error) {
	k.utils.log.Info(fmt.Sprintf("running: %s", strings.Join(cmd.Args, " ")))
	return cmd.CombinedOutput()
}

// --- k8SCliOutput implementation ---

func (o *k8SCliOutput) Bytes() []byte {
	return o.output
}

func (o *k8SCliOutput) String() string {
	return string(o.output)
}

func (o *k8SCliOutput) Object(obj any) error {
	o.utils.log.Info("Unmarshalling output", "format", o.format, "type", reflect.TypeOf(obj).String())
	format := strings.ToLower(o.format)
	if strings.Contains(format, "=") {
		parts := strings.SplitN(format, "=", 2)
		format = strings.TrimSpace(parts[0])
	}
	switch format {
	case "yaml":
		return yaml.Unmarshal(o.output, obj)

	case "json":
		return json.Unmarshal(o.output, obj)
	case "jsonpath":
		// For jsonpath, we expect obj to be a pointer to a slice of strings
		if ptr, ok := obj.(*[]string); ok {
			*ptr = strings.Split(string(o.output), "\n")
			return nil
		}
		return fmt.Errorf("jsonpath format expects *[]string, got %T", obj)
	}
	return fmt.Errorf("unsupported format: %s", o.format)
}

func (k *k8SCliOutput) RemoveWhitespace(str string) string {
	return k.utils.RemoveWhitespace(str)
}

func (k *k8SCliOutput) MinimizeOutput(str string) string {
	return k.utils.MinimizeOutput(str)
}

func (k *k8SCliOutput) GetNonEmptyLines(output string) []string {
	return k.utils.GetNonEmptyLines(output)
}

// --- K8SClientWrapper implementation ---

func (k *k8SClientWrapper) Create(resource, name string) *k8SClientWrapper {
	// Not implemented: requires object type
	return k
}

func (k *k8SClientWrapper) Apply(resource, name string) *k8SClientWrapper {
	// Not implemented: requires patch logic
	return k
}

func (k *k8SClientWrapper) Replace(resource, name string) *k8SClientWrapper {
	// Not implemented: requires replace logic
	return k
}

func (k *k8SClientWrapper) Delete(resource, name string) *k8SClientWrapper {
	// Not implemented: requires object type
	return k
}

func (k *k8SClientWrapper) Get(resource, name string) *k8SClientWrapper {
	// Not implemented: requires object type
	return k
}

func (k *k8SClientWrapper) Describe(resource, name string) *k8SClientWrapper {
	// Not implemented: describe is not a native client.Client operation
	return k
}

func (k *k8SClientWrapper) GetResource(obj any, name string) *k8SClientWrapper {
	// Example: get resource by name
	key := client.ObjectKey{Name: name, Namespace: k.namespace}
	if co, ok := obj.(client.Object); ok {
		err := k.client.Get(context.TODO(), key, co)
		if err != nil {
			k.utils.log.Error(err, "failed to get resource", "name", name)
		}
	} else {
		k.utils.log.Error(nil, "object does not implement client.Object", "name", name)
	}
	return k
}

func (k *k8SClientWrapper) Wait(resource, name string) *k8SClientWrapper {
	// Not implemented: would require polling logic
	return k
}

func (k *k8SClientWrapper) WithSelector(selectors ...string) *k8SClientWrapper {
	// Not implemented: would require ListOptions
	return k
}

func (k *k8SClientWrapper) For(condition string) *k8SClientWrapper {
	// Not implemented: would require custom wait logic
	return k
}

func (k *k8SClientWrapper) WithTimeout(timeout time.Duration) *k8SClientWrapper {
	k.timeout = timeout
	return k
}

func (k *k8SClientWrapper) ShowAll() *k8SClientWrapper {
	// Not implemented: would require ListOptions
	return k
}

func (k *k8SClientWrapper) WithFormat(format string) *k8SClientWrapper {
	k.utils.log.Info("Not implemented: format is not relevant for client.Client")
	return k
}

func (k *k8SClientWrapper) InNamespace(namespace string) *k8SClientWrapper {
	k.namespace = namespace
	return k
}

func (k *k8SClientWrapper) InAllNamespaces() *k8SClientWrapper {
	k.namespace = ""
	return k
}

func (k *k8SClientWrapper) UseCluster(cluster string) *k8SClientWrapper {
	k.utils.log.Info("Not implemented: client.Client does not support cluster switching")
	return k
}

func (k *k8SClientWrapper) UseContext(context string) *k8SClientWrapper {
	k.utils.log.Info("Not implemented: client.Client does not support context switching")
	return k
}

func (k *k8SClientWrapper) Do() (*k8SCliOutput, error) {
	// Not implemented: would require tracking last operation
	return nil, nil
}

func (k *k8SClientWrapper) RemoveWhitespace(str string) string {
	return k.utils.RemoveWhitespace(str)
}

func (k *k8SClientWrapper) MinimizeOutput(str string) string {
	return k.utils.MinimizeOutput(str)
}

func (k *k8SClientWrapper) GetNonEmptyLines(output string) []string {
	return k.utils.GetNonEmptyLines(output)
}

// Support functions

func (k *k8SUtilities) RemoveWhitespace(str string) string {
	var b strings.Builder
	b.Grow(len(str))
	for _, ch := range str {
		if !unicode.IsSpace(ch) {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

// GetNonEmptyLines converts given command output string into individual objects
// according to line breakers, and ignores the empty elements in it.
func (k *k8SUtilities) GetNonEmptyLines(output string) []string {
	var res []string
	elements := strings.SplitSeq(output, "\n")
	for element := range elements {
		if k.RemoveWhitespace(element) != "" {
			res = append(res, element)
		}
	}

	return res
}

// Try to unprettify JSON, otherwise just trim whitespace
func (k *k8SUtilities) MinimizeOutput(s string) string {
	var obj interface{}
	if err := json.Unmarshal([]byte(s), &obj); err == nil {
		b, err := json.Marshal(obj)
		if err == nil {
			return string(b)
		}
	}
	return strings.TrimSpace(s)
}
