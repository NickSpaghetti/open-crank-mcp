package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/NickSpaghetti/open-crank-mcp/internal/build"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type BuildGameInput struct {
	SourceDir string `json:"source_dir" jsonschema:"path to the game's source directory"`
}

type BuildGameOutput struct {
	ProjectType string `json:"project_type"`
	PdxPath     string `json:"pdx_path"`
	Output      string `json:"output"`
}

func (s *Server) buildGame(_ context.Context, _ *mcp.CallToolRequest, in BuildGameInput) (*mcp.CallToolResult, BuildGameOutput, error) {
	paths, errResult := s.requireSDK()
	if errResult != nil {
		return errResult, BuildGameOutput{}, nil
	}

	var (
		result      build.BuildResult
		manualSteps []string
		err         error
	)
	if s.harnessFS != nil {
		staged, stageErr := stage.Build(in.SourceDir, paths, stage.Options{HarnessFS: s.harnessFS})
		result = staged.BuildResult
		manualSteps = staged.Stage.ManualSteps
		err = stageErr
	} else {
		result, err = build.Build(in.SourceDir, paths)
	}

	output := result.Output
	if len(manualSteps) > 0 {
		note := "\n[open-crank-mcp] staged harness injection reported manual steps:\n- " + strings.Join(manualSteps, "\n- ")
		output = strings.TrimSpace(output + note)
	}

	out := BuildGameOutput{
		ProjectType: result.ProjectType.String(),
		PdxPath:     result.PdxPath,
		Output:      output,
	}
	if err != nil {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("build failed: %v\n%s", err, output)}},
		}, out, nil
	}
	return nil, out, nil
}
