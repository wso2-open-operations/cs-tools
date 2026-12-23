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

import type { JSX } from "react";
import EncodeDecodeTool, { type EncodeDecodeToolProps } from "@features/csm-tools/components/EncodeDecodeTool";
import { decodeBase64UrlText, encodeBase64UrlText } from "@features/csm-tools/utils/base64";

export default function Base64UrlTool({ initialMode }: Pick<EncodeDecodeToolProps, "initialMode">): JSX.Element {
  return (
    <EncodeDecodeTool
      title="Base64URL"
      description="Base64 with the URL-safe alphabet and no padding. Decoding reads it with or without padding."
      initialMode={initialMode}
      encode={{
        transform: encodeBase64UrlText,
        inputLabel: "Input (plain text)",
        outputLabel: "Output (Base64URL, no padding)",
        inputPlaceholder: "Enter text to encode",
        outputPlaceholder: "URL-safe Base64 output appears here",
      }}
      decode={{
        transform: decodeBase64UrlText,
        inputLabel: "Input (Base64URL)",
        outputLabel: "Output (plain text)",
        inputPlaceholder: "Enter a URL-safe Base64 string to decode",
        outputPlaceholder: "Decoded output appears here",
      }}
    />
  );
}
