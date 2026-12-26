"""Stages the Go sources a binary links, for tests that scan them.

A test that reads another service's source sees only what `data` stages, so a
hand-kept file list scans less under Bazel than under `go test`. This collects
every library's sources from the build graph instead.
"""

_SourcesInfo = provider(
    doc = "Go source files of a target and everything it links.",
    fields = ["files"],
)

def _collect(target, ctx):
    own = []
    if not target.label.workspace_name:
        own = [f for f in getattr(ctx.rule.files, "srcs", []) if f.extension == "go" and f.is_source]
    deps = getattr(ctx.rule.attr, "deps", []) + getattr(ctx.rule.attr, "embed", [])
    return [_SourcesInfo(files = depset(own, transitive = [d[_SourcesInfo].files for d in deps if _SourcesInfo in d]))]

_sources_aspect = aspect(implementation = _collect, attr_aspects = ["deps", "embed"])

def _go_sources(ctx):
    all_files = depset(transitive = [t[_SourcesInfo].files for t in ctx.attr.targets])
    wanted = [f for f in all_files.to_list() if f.short_path.startswith(ctx.attr.prefix)]
    return [DefaultInfo(files = depset(wanted), runfiles = ctx.runfiles(files = wanted))]

go_sources = rule(
    implementation = _go_sources,
    attrs = {
        "prefix": attr.string(mandatory = True, doc = "Keep only files under this repository path."),
        "targets": attr.label_list(aspects = [_sources_aspect]),
    },
)
