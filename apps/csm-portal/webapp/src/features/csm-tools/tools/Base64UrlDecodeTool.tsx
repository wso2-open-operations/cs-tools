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
import { decodeBase64UrlText } from "@features/csm-tools/utils/base64";

export default function Base64UrlDecodeTool(): JSX.Element {
  return (
    <ToolPanel title="Base64URL Decode" description="Reads Base64URL, with or without padding.">
      <IoTool
        inputLabel="Input (Base64URL)"
        outputLabel="Output (plain text)"
        inputPlaceholder="Enter a URL-safe Base64 string to decode"
        outputPlaceholder="Decoded output appears here"
        transform={decodeBase64UrlText}
      />
    </ToolPanel>
  );
}
