// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/itchyny/gojq"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// maxRawFile bounds a file of --rawfile, which goes into one message.
const maxRawFile = 50 << 20

// RawFiles reads name=file values as jq's --rawfile does: each name gets the
// text of its file.
func RawFiles(in *core.Input, values []string) ([]Binding, error) {
	var vars []Binding
	taken := map[string]bool{}
	for _, v := range values {
		name, file, _ := strings.Cut(v, "=")
		name = strings.TrimPrefix(name, "$")
		switch {
		case file == "":
			return nil, core.UsageErr("use --rawfile name=file, then $name", "bad --rawfile %q: no file", v)
		case !identKey.MatchString(name):
			return nil, core.UsageErr("use a name of letters, digits and _ that does not start with a digit", "bad --rawfile %q: $%s cannot be a name", v, name)
		case taken[name]:
			return nil, core.UsageErr("give each file a name of its own", "$%s is bound twice", name)
		}
		taken[name] = true
		data, err := fsx.ReadFile(in.Path(file), maxRawFile)
		if err != nil {
			return nil, core.PathErr(file, err)
		}
		if !utf8.Valid(data) {
			return nil, core.Errf(core.ExitPrecondition, "save it as UTF-8", "%s is not UTF-8 text", file)
		}
		vars = append(vars, Binding{Name: name, Value: strings.TrimPrefix(string(data), "\ufeff")})
	}
	return vars, nil
}

// Text runs a jq expression that sees vars only, and returns its one result: a
// string as it is, another value as JSON. Next is what to do after an error in
// the expression. The memory has the limit of Run; the time is that of ctx.
func Text(ctx context.Context, src string, vars []Binding, next string) (string, error) {
	code, vals, err := compile(src, nil, vars)
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) {
			e.Next = next
		}
		return "", err
	}
	most, err := memoryLimit(ctx)
	if err != nil {
		return "", err
	}
	ctx, stop := core.LimitMemory(ctx, most)
	defer stop()
	iter := code.RunWithContext(ctx, nil, vals...)
	v, ok := iter.Next()
	more := false
	if _, failed := v.(error); ok && !failed {
		var second any // any-ok: decoded JSON
		if second, more = iter.Next(); more {
			if _, failed := second.(error); failed {
				v = second
			}
		}
	}
	if errors.Is(context.Cause(ctx), core.ErrMemory) {
		return "", memoryErr(ctx, most)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", core.Errf(core.ExitTimeout, "narrow the expression, or raise --timeout", "%s: timed out", core.Quote(src))
	}
	if err, failed := v.(error); failed {
		return "", core.Errf(core.ExitFailed, next, "%s: %v", core.Quote(src), err)
	}
	if !ok {
		return "", core.UsageErr(next, "%s gives no value", core.Quote(src))
	}
	if more {
		return "", core.UsageErr(next, "%s gives more than one value", core.Quote(src))
	}
	if s, isText := v.(string); isText {
		return s, nil
	}
	b, err := gojq.Marshal(v)
	return string(b), err
}
