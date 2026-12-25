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

import { useMemo, type JSX } from "react";
import AsyncEntityMultiSelect from "@components/AsyncEntityMultiSelect";
import { useSearchItServices } from "@api/useSearchItServices";
import { useServiceNames } from "@api/useServiceNames";

interface ServiceFilterMultiSelectProps {
  id: string;
  label: string;
  placeholder: string;
  values: string[];
  onChange: (next: string[]) => void;
}

/**
 * The Service picker for operations filters, with the selected services' names
 * looked up by id, so a service restored from the URL or a saved view is shown
 * by name rather than its id. A failed or missing lookup keeps the id.
 */
export default function ServiceFilterMultiSelect(props: ServiceFilterMultiSelectProps): JSX.Element {
  const names = useServiceNames(props.values);
  const knownLabels = useMemo(() => Object.fromEntries(names), [names]);
  return (
    <AsyncEntityMultiSelect
      {...props}
      useSearch={useSearchItServices}
      getId={(svc) => svc.id}
      getLabel={(svc) => svc.name ?? svc.id}
      knownLabels={knownLabels}
      compactSelectedValues
    />
  );
}
