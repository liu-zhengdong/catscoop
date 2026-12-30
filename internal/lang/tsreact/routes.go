package tsreact

import (
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	gts "github.com/odvcencio/gotreesitter"
)

func httpMethod(name string) bool {
	switch name {
	case "get", "post", "put", "patch", "delete", "head", "options", "all":
		return true
	}
	return false
}

// Recognize registrations, not client requests, Map.get or app.get(setting).
// Express can put the path on the verb or on a preceding .route(path).
func (a *tsAnalyzer) collectRoute(call, member *gts.Node) {
	method := lang.FieldText(member, a.l, "property", a.src)
	if !httpMethod(method) {
		return
	}
	path, hasHandler := a.routeArgs(call)
	if path == nil {
		return
	}
	obj := member.ChildByFieldName("object", a.l)
	for obj != nil && obj.Type(a.l) == "call_expression" {
		fn := obj.ChildByFieldName("function", a.l)
		verb := lang.FieldText(fn, a.l, "property", a.src)
		if verb == "route" {
			path, _ = a.routeArgs(obj)
			hasHandler = true // The verb's first argument is the handler.
		} else if !httpMethod(verb) {
			return
		}
		obj = fn.ChildByFieldName("object", a.l)
	}
	if obj == nil || path == nil || !hasHandler {
		return
	}
	receiver := obj.Text(a.src)
	if obj.Type(a.l) == "member_expression" {
		receiver = lang.FieldText(obj, a.l, "property", a.src)
	}
	if receiver == "app" || receiver == "router" || receiver == "server" || receiver == "fastify" || strings.HasSuffix(receiver, "Router") {
		a.addRoutePath(strings.ToUpper(method), path)
	}
}

func (a *tsAnalyzer) routeArgs(call *gts.Node) (first *gts.Node, hasMore bool) {
	args := call.ChildByFieldName("arguments", a.l)
	if args == nil || args.Type(a.l) != "arguments" {
		return nil, false
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Type(a.l) == "comment" {
			continue
		}
		if first != nil {
			return first, true
		}
		first = arg
	}
	return
}

func (a *tsAnalyzer) addRoutePath(method string, arg *gts.Node) {
	switch arg.Type(a.l) {
	case "array":
		for i := 0; i < arg.NamedChildCount(); i++ {
			a.addRoutePath(method, arg.NamedChild(i))
		}
	case "string", "template_string":
		path := unquote(arg.Text(a.src))
		if strings.HasPrefix(path, "/") && !strings.Contains(path, "${") {
			a.ir.Routes = append(a.ir.Routes, method+" "+path)
		}
	}
}
