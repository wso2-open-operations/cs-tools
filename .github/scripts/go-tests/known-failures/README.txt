# Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
#
# WSO2 LLC. licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
# under the License.

# Known failures, one file per module: <name>.txt, where <name> is the module
# directory with "/" replaced by "-". One test name per line with its leading
# "Test" removed (a regular expression, anchored; passed to `go test -skip`),
# optionally followed by "| reason". Blank lines and # lines are ignored.
# This is debt, not a verdict: do not add a test to get a PR green.
# Today every discovered module passes, so there are no entries.
