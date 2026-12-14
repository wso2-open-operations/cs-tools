# Known failures, one file per module: <name>.txt, where <name> is the module
# directory with "/" replaced by "-". One test name per line with its leading
# "Test" removed (a regular expression, anchored; passed to `go test -skip`),
# optionally followed by "| reason". Blank lines and # lines are ignored.
# This is debt, not a verdict: do not add a test to get a PR green.
# Today every discovered module passes, so there are no entries.
