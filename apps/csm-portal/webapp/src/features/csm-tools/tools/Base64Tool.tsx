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
import { decodeBase64Text, encodeBase64Text } from "@features/csm-tools/utils/base64";

export default function Base64Tool({ initialMode }: Pick<EncodeDecodeToolProps, "initialMode">): JSX.Element {
  return (
    <EncodeDecodeTool
      title="Base64"
      description="Encodes text to Base64 or decodes it back (UTF-8)."
      initialMode={initialMode}
      encode={{
        transform: encodeBase64Text,
        inputLabel: "Input (plain text)",
        outputLabel: "Output (Base64)",
        inputPlaceholder: "Enter text to encode",
        outputPlaceholder: "Encoded output appears here",
      }}
      decode={{
        transform: decodeBase64Text,
        inputLabel: "Input (Base64)",
        outputLabel: "Output (plain text)",
        inputPlaceholder: "Enter a Base64 string to decode",
        outputPlaceholder: "Decoded output appears here",
      }}
    />
  );
}
