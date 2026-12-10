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

package smegitissue

import (
	"strings"
	"sync/atomic"
)

// Room is the Chat room saved for an SME team on the Alert Settings SME tab:
// the client holding its space and the audience that names it there.
type Room struct {
	Chat     ChatSender
	Audience string
}

// Rooms holds the saved SME rooms by team key. The notifier reads them once
// the paging configuration loads, after the consumers start, so they are set
// late and read by the ticker meanwhile: Set swaps the whole map at once.
type Rooms struct {
	m atomic.Pointer[map[string]Room]
}

// NewRooms returns an empty set: no team gets a Chat card until Set.
func NewRooms() *Rooms { return &Rooms{} }

// Set replaces the rooms. Keys are SME team keys, matched ignoring case and
// surrounding spaces; a room with no client is left out.
func (r *Rooms) Set(rooms map[string]Room) {
	m := make(map[string]Room, len(rooms))
	for k, room := range rooms {
		if key := roomKey(k); key != "" && room.Chat != nil {
			m[key] = room
		}
	}
	r.m.Store(&m)
}

// Len is how many teams have a room.
func (r *Rooms) Len() int {
	if r == nil {
		return 0
	}
	if m := r.m.Load(); m != nil {
		return len(*m)
	}
	return 0
}

func (r *Rooms) lookup(teamKey string) (Room, bool) {
	if r == nil {
		return Room{}, false
	}
	m := r.m.Load()
	if m == nil {
		return Room{}, false
	}
	room, ok := (*m)[roomKey(teamKey)]
	return room, ok
}

func roomKey(k string) string { return strings.ToLower(strings.TrimSpace(k)) }
