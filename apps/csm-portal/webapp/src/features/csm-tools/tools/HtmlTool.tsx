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
import { decodeHtmlText, encodeHtmlText } from "@features/csm-tools/utils/htmlEntities";

export default function HtmlTool({ initialMode }: Pick<EncodeDecodeToolProps, "initialMode">): JSX.Element {
  return (
    <EncodeDecodeTool
      title="HTML"
      description="Escapes ampersands, angle brackets and quotes as HTML entities, or turns entities back into text. The input is read as text, never as markup."
      initialMode={initialMode}
      encode={{
        transform: encodeHtmlText,
        inputLabel: "Input (plain text)",
        outputLabel: "Output (HTML-encoded)",
        inputPlaceholder: "Enter text to encode",
        outputPlaceholder: "Encoded output appears here",
      }}
      decode={{
        transform: decodeHtmlText,
        inputLabel: "Input (HTML-encoded)",
        outputLabel: "Output (plain text)",
        inputPlaceholder: "Enter an HTML-encoded string to decode",
        outputPlaceholder: "Decoded output appears here",
      }}
    />
  );
}
