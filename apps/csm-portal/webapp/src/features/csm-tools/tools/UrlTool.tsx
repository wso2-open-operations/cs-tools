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
import { decodeUrlText, encodeUrlText } from "@features/csm-tools/utils/urlCodec";

export default function UrlTool({ initialMode }: Pick<EncodeDecodeToolProps, "initialMode">): JSX.Element {
  return (
    <EncodeDecodeTool
      title="URL"
      description="Percent-encodes text for use in a URL, or turns percent-encoded text back into plain text."
      initialMode={initialMode}
      encode={{
        transform: encodeUrlText,
        inputLabel: "Input (raw)",
        outputLabel: "Output (encoded)",
        inputPlaceholder: "Enter text or a URL to encode",
        outputPlaceholder: "URL-encoded output appears here",
      }}
      decode={{
        transform: decodeUrlText,
        inputLabel: "Input (encoded)",
        outputLabel: "Output (plain text)",
        inputPlaceholder: "Enter a URL-encoded string to decode",
        outputPlaceholder: "Decoded output appears here",
      }}
    />
  );
}
