package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"text/template"

	"github.com/ghodss/yaml"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type OutputFunc func(res any)

func (root *Root) defaultPrintFunc(res any) {
	if fm := root.Config().Format; fm != "" {
		if strings.HasPrefix(fm, "@") {
			path := strings.TrimPrefix(fm, "@")

			content, err := os.ReadFile(path)
			if err != nil {
				root.fatal("failed to read format from file", "path", path, "error", err)
			}

			fm = string(content)
		}

		tmp, err := template.New("").Parse(fm)
		if err != nil {
			root.fatal("failed to parse --format template", "error", err)
		}

		if err := tmp.Execute(os.Stdout, res); err != nil {
			root.fatal("failed to execute --format template", "error", err)
		}

		return
	}

	var buf []byte

	if msg, ok := res.(proto.Message); ok {
		var err error
		opts := protojson.MarshalOptions{
			Multiline:     true,
			Indent:        "  ",
			UseProtoNames: root.UseProtoFieldNames(),
		}

		buf, err = opts.Marshal(msg)
		if err != nil {
			root.fatal("failed to marshal protobuf message", "error", err)
		}
	} else {
		var b = new(bytes.Buffer)

		enc := json.NewEncoder(b)
		enc.SetIndent("", "  ")

		if err := enc.Encode(res); err != nil {
			root.fatal("failed to encode JSON", "error", err)
		}

		buf = b.Bytes()
	}

	var blob []byte

	if root.Config().OutputYAML {
		var err error
		blob, err = yaml.JSONToYAML(buf)
		if err != nil {
			root.fatal("failed to convert JSON to YAML", "error", err)
		}
	} else {
		blob = buf
	}

	if _, err := io.Copy(os.Stdout, bytes.NewReader(blob)); err != nil {
		root.fatal("failed to write output", "error", err)
	}
}
