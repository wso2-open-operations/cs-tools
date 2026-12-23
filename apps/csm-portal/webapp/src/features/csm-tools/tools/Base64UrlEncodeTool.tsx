// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import type { JSX } from "react";
import IoTool from "@features/csm-tools/components/IoTool";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import { encodeBase64UrlText } from "@features/csm-tools/utils/base64";

export default function Base64UrlEncodeTool(): JSX.Element {
  return (
    <ToolPanel title="Base64URL Encode" description="Base64 with the URL-safe alphabet and no padding.">
      <IoTool
        inputLabel="Input (plain text)"
        outputLabel="Output (Base64URL, no padding)"
        inputPlaceholder="Enter text to encode"
        outputPlaceholder="URL-safe Base64 output appears here"
        transform={encodeBase64UrlText}
      />
    </ToolPanel>
  );
}
