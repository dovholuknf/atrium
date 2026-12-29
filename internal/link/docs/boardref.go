package docs

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/docshare"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/ctl"
)

// A board link handed to a card, read by `atrium drop get <link>` (f-045).
//
// A board link is the address a human's browser reaches the hub on, and a room's machine often cannot reach it: it
// reaches the hub only over the room link. So the hub reads the link for the caller and writes the bytes into the
// caller's own card through the same room door a drop get uses. Three shapes, on any host:
//
//	/d/<slug>[@n], /_hub/docs/<slug>/raw[?v=n]   a hub document
//	/_hub/files/<name>/raw                        a drop file
//	/room/<room>/<card>/files/<path>              a file in a card, what atrium_link answers
//
// A card's file is read through its room's `GET /v1/tasks/{id}/files`, held to that card by internal/safepath, and
// meets the secret checks by resolved name and by content, as a put does. The board already shows it to anyone past
// its password, so this reads nothing the board does not.

// BoardRef is a board link, parsed.
type BoardRef struct {
	Doc  string
	Ver  int
	Drop string
	Room string
	Card string
	Path string
}

// ParseBoardRef reads a board link, full or as a path. A bare drop name is not one.
func ParseBoardRef(s string) (BoardRef, bool) {
	s = strings.TrimSpace(s)
	var p, q string
	switch {
	case strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://"):
		u, err := url.Parse(s)
		if err != nil {
			return BoardRef{}, false
		}
		p, q = u.EscapedPath(), u.RawQuery
	case strings.HasPrefix(s, "/"):
		p, q, _ = strings.Cut(s, "?")
		p, _, _ = strings.Cut(p, "#")
	default:
		return BoardRef{}, false
	}
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	seg := func(i int) string {
		v, err := url.PathUnescape(parts[i])
		if err != nil {
			return ""
		}
		return v
	}
	switch {
	case len(parts) >= 2 && parts[0] == "d":
		un, err := url.PathUnescape(p)
		if err != nil {
			return BoardRef{}, false
		}
		slug, n, ok := ParseDocPath(un)
		return BoardRef{Doc: slug, Ver: n}, ok
	case len(parts) == 4 && parts[0] == "_hub" && parts[1] == "docs" && parts[3] == "raw":
		slug := seg(2)
		if !hubstore.ValidDocSlug(slug) {
			return BoardRef{}, false
		}
		v, _ := url.ParseQuery(q)
		n, _ := strconv.Atoi(v.Get("v"))
		return BoardRef{Doc: slug, Ver: max(n, 0)}, true
	case len(parts) == 4 && parts[0] == "_hub" && parts[1] == "files" && parts[3] == "raw":
		name := seg(2)
		return BoardRef{Drop: name}, name != ""
	case len(parts) >= 5 && parts[0] == "room" && parts[3] == "files":
		rest, err := url.PathUnescape(strings.Join(parts[4:], "/"))
		if err != nil || rest == "" || seg(1) == "" || seg(2) == "" {
			return BoardRef{}, false
		}
		return BoardRef{Room: seg(1), Card: strings.TrimPrefix(seg(2), "@"), Path: rest}, true
	}
	return BoardRef{}, false
}

// readBoardRef is the bytes a board link names and the file name to write them as.
func (c *MCP) readBoardRef(ctx context.Context, st *hubstore.Store, ref BoardRef) ([]byte, string, error) {
	switch {
	case ref.Doc != "":
		f, v, err := st.DocOpen(ref.Doc, ref.Ver)
		if err != nil {
			return nil, "", publishError(err)
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(f)
		if err != nil {
			return nil, "", fmt.Errorf("reading the document from the hub: %w", err)
		}
		name := v.Name
		if name == "" {
			name = ref.Doc
		}
		return data, name, nil
	case ref.Drop != "":
		f, row, err := st.FileOpen(ref.Drop)
		if err != nil {
			return nil, "", publishError(err)
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(f)
		if err != nil {
			return nil, "", fmt.Errorf("reading the file from the drop: %w", err)
		}
		return data, row.Name, nil
	}
	if docshare.SecretFileName(ref.Path) {
		return nil, "", refuseCardFile("that file is refused by name (" + path.Base(ref.Path) + ")")
	}
	set, err := st.FileSettings()
	if err != nil {
		return nil, "", err
	}
	src, err := c.cardOn(ctx, ref.Room, ref.Card)
	if err != nil {
		return nil, "", err
	}
	data, rel, err := c.readCardFileWith(ctx, dropHTTP, dropTimeout, ref.Room, src, ref.Path, set.Caps.File)
	if err != nil {
		return nil, "", err
	}
	if docshare.SecretFileName(rel) {
		return nil, "", refuseCardFile(fmt.Sprintf("%s is a link to %s, which is refused by name", ref.Path, rel))
	}
	if rule := docshare.SecretContent(data); rule != "" {
		return nil, "", &Refusal{Status: http.StatusUnprocessableEntity, Rule: rule,
			Msg: "that file holds what looks like a secret (" + rule + "), so it was not copied"}
	}
	return data, path.Base(rel), nil
}

func refuseCardFile(msg string) error {
	return &Refusal{Status: http.StatusUnprocessableEntity, Rule: docshare.RuleFileName,
		Msg: msg + ". this check is a speed bump and not a guarantee"}
}

// cardOn finds the card a board link names on its room, by id, handle or alias.
func (c *MCP) cardOn(ctx context.Context, room, name string) (*ctl.Card, error) {
	var body struct {
		Tasks []ctl.Card `json:"tasks"`
	}
	if err := c.Ask(ctx, http.MethodGet, "/v1/tasks", room, nil, &body); err != nil {
		return nil, fmt.Errorf("could not read the cards on %s: %w", ctl.RoomName(room), err)
	}
	for i := range body.Tasks {
		if body.Tasks[i].ID == name {
			return &body.Tasks[i], nil
		}
	}
	if t := ctl.PickCard(body.Tasks, name); t != nil {
		return t, nil
	}
	for i := range body.Tasks {
		if body.Tasks[i].Alias != "" && body.Tasks[i].Alias == name {
			return &body.Tasks[i], nil
		}
	}
	return nil, &Refusal{Status: http.StatusNotFound, Msg: fmt.Sprintf("no card on %s answers to %q", ctl.RoomName(room), name)}
}
