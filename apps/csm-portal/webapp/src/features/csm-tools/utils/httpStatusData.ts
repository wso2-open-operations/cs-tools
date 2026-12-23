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

export interface HttpStatus {
  code: number;
  name: string;
  description: string;
}

export const HTTP_STATUSES: ReadonlyArray<HttpStatus> = [
  { code: 100, name: "Continue", description: "Request received, please continue." },
  { code: 101, name: "Switching Protocols", description: "Switching to protocol specified in Upgrade header." },
  { code: 102, name: "Processing", description: "Server has received and is processing the request (WebDAV)." },
  { code: 103, name: "Early Hints", description: "Used with the Link header to allow preloading resources." },
  { code: 200, name: "OK", description: "Request succeeded." },
  { code: 201, name: "Created", description: "Request succeeded and a new resource was created." },
  { code: 202, name: "Accepted", description: "Request received but not yet acted upon." },
  { code: 203, name: "Non-Authoritative Information", description: "A proxy modified the content of the origin server's successful response." },
  { code: 204, name: "No Content", description: "No content to send for this request." },
  { code: 205, name: "Reset Content", description: "Client should reset the document view." },
  { code: 206, name: "Partial Content", description: "Only part of the resource is being delivered (range requests)." },
  { code: 207, name: "Multi-Status", description: "Multiple status codes might be appropriate (WebDAV)." },
  { code: 208, name: "Already Reported", description: "Members of a DAV binding already enumerated (WebDAV)." },
  { code: 226, name: "IM Used", description: "Server fulfilled GET using instance manipulations." },
  { code: 300, name: "Multiple Choices", description: "Multiple options for the resource." },
  { code: 301, name: "Moved Permanently", description: "Resource has moved permanently to a new URL." },
  { code: 302, name: "Found", description: "Resource temporarily at a different URI." },
  { code: 303, name: "See Other", description: "Response to request found at another URI using GET." },
  { code: 304, name: "Not Modified", description: "Resource has not been modified since last request." },
  { code: 307, name: "Temporary Redirect", description: "Request should be repeated with another URI using same method." },
  { code: 308, name: "Permanent Redirect", description: "Resource has moved permanently; repeat with same method." },
  { code: 400, name: "Bad Request", description: "Server cannot process request due to client error." },
  { code: 401, name: "Unauthorized", description: "Authentication is required and has failed or not been provided." },
  { code: 402, name: "Payment Required", description: "Reserved for future use." },
  { code: 403, name: "Forbidden", description: "Server refuses to authorize the request." },
  { code: 404, name: "Not Found", description: "Requested resource could not be found." },
  { code: 405, name: "Method Not Allowed", description: "Request method is not supported for the resource." },
  { code: 406, name: "Not Acceptable", description: "Response does not match the Accept headers." },
  { code: 407, name: "Proxy Authentication Required", description: "Client must authenticate with the proxy." },
  { code: 408, name: "Request Timeout", description: "Server timed out waiting for the request." },
  { code: 409, name: "Conflict", description: "Request conflict with the current state of the resource." },
  { code: 410, name: "Gone", description: "Resource requested is no longer available." },
  { code: 411, name: "Length Required", description: "Content-Length header field required." },
  { code: 412, name: "Precondition Failed", description: "Client preconditions given in headers not met." },
  { code: 413, name: "Content Too Large", description: "Request body exceeds server-defined limits." },
  { code: 414, name: "URI Too Long", description: "URI requested by client is longer than server will process." },
  { code: 415, name: "Unsupported Media Type", description: "Media format of request data not supported." },
  { code: 416, name: "Range Not Satisfiable", description: "Range specified by Range header cannot be fulfilled." },
  { code: 417, name: "Expectation Failed", description: "Expect request-header field cannot be met." },
  { code: 418, name: "I'm a Teapot", description: "Server refuses to brew coffee because it is a teapot (RFC 2324)." },
  { code: 421, name: "Misdirected Request", description: "Request directed at a server not able to produce a response." },
  { code: 422, name: "Unprocessable Content", description: "Request well-formed but semantically erroneous (WebDAV)." },
  { code: 423, name: "Locked", description: "Resource being accessed is locked (WebDAV)." },
  { code: 424, name: "Failed Dependency", description: "Request failed due to failure of a previous request (WebDAV)." },
  { code: 425, name: "Too Early", description: "Server unwilling to risk processing a request that might be replayed." },
  { code: 426, name: "Upgrade Required", description: "Client should switch to a different protocol." },
  { code: 428, name: "Precondition Required", description: "Origin server requires the request to be conditional." },
  { code: 429, name: "Too Many Requests", description: "User has sent too many requests in a given amount of time (rate limiting)." },
  { code: 431, name: "Request Header Fields Too Large", description: "Server unwilling to process; header fields too large." },
  { code: 451, name: "Unavailable For Legal Reasons", description: "Resource unavailable due to legal demands." },
  { code: 500, name: "Internal Server Error", description: "Generic error when no specific message is suitable." },
  { code: 501, name: "Not Implemented", description: "Server does not support the functionality required." },
  { code: 502, name: "Bad Gateway", description: "Server acting as gateway received an invalid response." },
  { code: 503, name: "Service Unavailable", description: "Server not ready to handle request (down or overloaded)." },
  { code: 504, name: "Gateway Timeout", description: "Server acting as gateway did not get a response in time." },
  { code: 505, name: "HTTP Version Not Supported", description: "HTTP version used in the request is not supported." },
  { code: 506, name: "Variant Also Negotiates", description: "Server has an internal configuration error." },
  { code: 507, name: "Insufficient Storage", description: "Method could not be performed; server storage full (WebDAV)." },
  { code: 508, name: "Loop Detected", description: "Server detected an infinite loop while processing the request (WebDAV)." },
  { code: 510, name: "Not Extended", description: "Further extensions required for the server to fulfil the request." },
  { code: 511, name: "Network Authentication Required", description: "Client needs to authenticate to gain network access." },
];
