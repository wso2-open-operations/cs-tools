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

/** MD5 of a string's UTF-8 bytes, as lowercase hex. Web Crypto has no MD5. */
export function md5(str: string): string {
  const b = new TextEncoder().encode(str);
  function add(x: number, y: number): number {
    const l = (x & 0xffff) + (y & 0xffff);
    return (((x >>> 16) + (y >>> 16) + (l >>> 16)) << 16) | (l & 0xffff);
  }
  function rol(n: number, s: number): number {
    return (n << s) | (n >>> (32 - s));
  }
  function cmn(q: number, a: number, b2: number, x: number, s: number, t: number): number {
    return add(rol(add(add(a, q), add(x, t)), s), b2);
  }
  function ff(a: number, b2: number, c: number, d: number, x: number, s: number, t: number): number {
    return cmn((b2 & c) | (~b2 & d), a, b2, x, s, t);
  }
  function gg(a: number, b2: number, c: number, d: number, x: number, s: number, t: number): number {
    return cmn((b2 & d) | (c & ~d), a, b2, x, s, t);
  }
  function hh(a: number, b2: number, c: number, d: number, x: number, s: number, t: number): number {
    return cmn(b2 ^ c ^ d, a, b2, x, s, t);
  }
  function ii(a: number, b2: number, c: number, d: number, x: number, s: number, t: number): number {
    return cmn(c ^ (b2 | ~d), a, b2, x, s, t);
  }
  const w = new Int32Array((((b.length + 8) >> 6) + 1) * 16);
  for (let i = 0; i < b.length; i++) w[i >> 2] |= b[i] << ((i % 4) * 8);
  w[b.length >> 2] |= 0x80 << ((b.length % 4) * 8);
  w[w.length - 2] = b.length * 8;
  let a = 1732584193;
  let bv = -271733879;
  let c = -1732584194;
  let d = 271733878;
  for (let i = 0; i < w.length; i += 16) {
    const [A, B, C, D] = [a, bv, c, d];
    a = ff(a, bv, c, d, w[i], 7, -680876936); d = ff(d, a, bv, c, w[i + 1], 12, -389564586); c = ff(c, d, a, bv, w[i + 2], 17, 606105819); bv = ff(bv, c, d, a, w[i + 3], 22, -1044525330);
    a = ff(a, bv, c, d, w[i + 4], 7, -176418897); d = ff(d, a, bv, c, w[i + 5], 12, 1200080426); c = ff(c, d, a, bv, w[i + 6], 17, -1473231341); bv = ff(bv, c, d, a, w[i + 7], 22, -45705983);
    a = ff(a, bv, c, d, w[i + 8], 7, 1770035416); d = ff(d, a, bv, c, w[i + 9], 12, -1958414417); c = ff(c, d, a, bv, w[i + 10], 17, -42063); bv = ff(bv, c, d, a, w[i + 11], 22, -1990404162);
    a = ff(a, bv, c, d, w[i + 12], 7, 1804603682); d = ff(d, a, bv, c, w[i + 13], 12, -40341101); c = ff(c, d, a, bv, w[i + 14], 17, -1502002290); bv = ff(bv, c, d, a, w[i + 15], 22, 1236535329);
    a = gg(a, bv, c, d, w[i + 1], 5, -165796510); d = gg(d, a, bv, c, w[i + 6], 9, -1069501632); c = gg(c, d, a, bv, w[i + 11], 14, 643717713); bv = gg(bv, c, d, a, w[i + 0], 20, -373897302);
    a = gg(a, bv, c, d, w[i + 5], 5, -701558691); d = gg(d, a, bv, c, w[i + 10], 9, 38016083); c = gg(c, d, a, bv, w[i + 15], 14, -660478335); bv = gg(bv, c, d, a, w[i + 4], 20, -405537848);
    a = gg(a, bv, c, d, w[i + 9], 5, 568446438); d = gg(d, a, bv, c, w[i + 14], 9, -1019803690); c = gg(c, d, a, bv, w[i + 3], 14, -187363961); bv = gg(bv, c, d, a, w[i + 8], 20, 1163531501);
    a = gg(a, bv, c, d, w[i + 13], 5, -1444681467); d = gg(d, a, bv, c, w[i + 2], 9, -51403784); c = gg(c, d, a, bv, w[i + 7], 14, 1735328473); bv = gg(bv, c, d, a, w[i + 12], 20, -1926607734);
    a = hh(a, bv, c, d, w[i + 5], 4, -378558); d = hh(d, a, bv, c, w[i + 8], 11, -2022574463); c = hh(c, d, a, bv, w[i + 11], 16, 1839030562); bv = hh(bv, c, d, a, w[i + 14], 23, -35309556);
    a = hh(a, bv, c, d, w[i + 1], 4, -1530992060); d = hh(d, a, bv, c, w[i + 4], 11, 1272893353); c = hh(c, d, a, bv, w[i + 7], 16, -155497632); bv = hh(bv, c, d, a, w[i + 10], 23, -1094730640);
    a = hh(a, bv, c, d, w[i + 13], 4, 681279174); d = hh(d, a, bv, c, w[i + 0], 11, -358537222); c = hh(c, d, a, bv, w[i + 3], 16, -722521979); bv = hh(bv, c, d, a, w[i + 6], 23, 76029189);
    a = hh(a, bv, c, d, w[i + 9], 4, -640364487); d = hh(d, a, bv, c, w[i + 12], 11, -421815835); c = hh(c, d, a, bv, w[i + 15], 16, 530742520); bv = hh(bv, c, d, a, w[i + 2], 23, -995338651);
    a = ii(a, bv, c, d, w[i + 0], 6, -198630844); d = ii(d, a, bv, c, w[i + 7], 10, 1126891415); c = ii(c, d, a, bv, w[i + 14], 15, -1416354905); bv = ii(bv, c, d, a, w[i + 5], 21, -57434055);
    a = ii(a, bv, c, d, w[i + 12], 6, 1700485571); d = ii(d, a, bv, c, w[i + 3], 10, -1894986606); c = ii(c, d, a, bv, w[i + 10], 15, -1051523); bv = ii(bv, c, d, a, w[i + 1], 21, -2054922799);
    a = ii(a, bv, c, d, w[i + 8], 6, 1873313359); d = ii(d, a, bv, c, w[i + 15], 10, -30611744); c = ii(c, d, a, bv, w[i + 6], 15, -1560198380); bv = ii(bv, c, d, a, w[i + 13], 21, 1309151649);
    a = ii(a, bv, c, d, w[i + 4], 6, -145523070); d = ii(d, a, bv, c, w[i + 11], 10, -1120210379); c = ii(c, d, a, bv, w[i + 2], 15, 718787259); bv = ii(bv, c, d, a, w[i + 9], 21, -343485551);
    a = add(a, A); bv = add(bv, B); c = add(c, C); d = add(d, D);
  }
  return [a, bv, c, d]
    .map((n) =>
      Array.from({ length: 4 }, (_, i) => ((n >> (i * 8)) & 0xff).toString(16).padStart(2, "0")).join(""),
    )
    .join("");
}

async function sha(algo: "SHA-1" | "SHA-256" | "SHA-512", text: string): Promise<string> {
  const buf = await crypto.subtle.digest(algo, new TextEncoder().encode(text));
  return Array.from(new Uint8Array(buf))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

export interface HashRow {
  algorithm: string;
  hash: string;
}

/** MD5, SHA-1, SHA-256 and SHA-512 of the text's UTF-8 bytes, in that order. */
export async function hashAll(text: string): Promise<HashRow[]> {
  const [h1, h256, h512] = await Promise.all([
    sha("SHA-1", text),
    sha("SHA-256", text),
    sha("SHA-512", text),
  ]);
  return [
    { algorithm: "MD5", hash: md5(text) },
    { algorithm: "SHA-1", hash: h1 },
    { algorithm: "SHA-256", hash: h256 },
    { algorithm: "SHA-512", hash: h512 },
  ];
}
