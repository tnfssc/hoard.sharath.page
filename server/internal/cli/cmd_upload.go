package cli

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

const cliChunkSize = 50 << 20 // 50 MiB, safely under Cloudflare's 100 MB cap

type cliFile struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	ExpiresAt   *int64 `json:"expiresAt"`
	CreatedAt   int64  `json:"createdAt"`
	URL         string `json:"url"`
}

func (c *ctx) upload(args []string) error {
	flags, pos, err := parseArgs(args, flagSpec{"ttl": true, "name": true})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 1, "upload <file> [--name <filename>] [--ttl <duration|never>]"); err != nil {
		return err
	}
	filePath := pos[0]
	f, err := os.Open(filePath)
	if err != nil {
		return &cliError{code: ExitFailure, kind: "io", msg: fmt.Sprintf("open %s: %v", filePath, err)}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return usageErr("%s is a directory; pass a file path", filePath)
	}
	filename := flags["name"]
	if filename == "" {
		filename = filepath.Base(filePath)
	}
	ttl := flags["ttl"]

	cl, err := c.client()
	if err != nil {
		return err
	}

	var uploaded cliFile
	if info.Size() <= cliChunkSize {
		q := url.Values{}
		if ttl != "" {
			q.Set("ttl", ttl)
		}
		endpoint := "/files/upload/" + url.PathEscape(filename)
		if encoded := q.Encode(); encoded != "" {
			endpoint += "?" + encoded
		}
		var res struct {
			File cliFile `json:"file"`
		}
		if err := cl.do("PUT", endpoint, streamBody{r: f, size: info.Size(), contentType: "application/octet-stream"}, &res); err != nil {
			return err
		}
		uploaded = res.File
	} else {
		var initRes struct {
			UploadID  string `json:"uploadId"`
			ChunkSize int64  `json:"chunkSize"`
		}
		if err := cl.do("POST", "/files/uploads", map[string]any{
			"filename": filename,
			"size":     info.Size(),
			"ttl":      ttl,
		}, &initRes); err != nil {
			return err
		}
		chunkSize := initRes.ChunkSize
		if chunkSize <= 0 || chunkSize > cliChunkSize {
			chunkSize = cliChunkSize
		}
		chunks := int((info.Size() + chunkSize - 1) / chunkSize)
		for i := 0; i < chunks; i++ {
			off := int64(i) * chunkSize
			n := min(chunkSize, info.Size()-off)
			sr := io.NewSectionReader(f, off, n)
			path := fmt.Sprintf("/files/uploads/%s/chunks/%d", initRes.UploadID, i)
			if err := cl.do("PUT", path, streamBody{r: sr, size: n, contentType: "application/octet-stream"}, nil); err != nil {
				_ = cl.do("DELETE", "/files/uploads/"+initRes.UploadID, nil, nil)
				return err
			}
		}
		var compRes struct {
			File cliFile `json:"file"`
		}
		if err := cl.do("POST", "/files/uploads/"+initRes.UploadID+"/complete", map[string]any{
			"chunks": chunks,
		}, &compRes); err != nil {
			return err
		}
		uploaded = compRes.File
	}

	c.out(uploaded, func(w io.Writer) {
		fmt.Fprintln(w, uploaded.URL)
	})
	return nil
}

func (c *ctx) filesCmd(args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		if _, pos, err := parseArgs(args, flagSpec{}); err != nil {
			return err
		} else if err := wantArgs(pos, 0, 0, "files [list]"); err != nil {
			return err
		}
		var res struct {
			Files []cliFile `json:"files"`
		}
		if err := cl.do("GET", "/files", nil, &res); err != nil {
			return err
		}
		c.out(res, func(w io.Writer) {
			if len(res.Files) == 0 {
				fmt.Fprintln(w, "No files.")
				return
			}
			for _, f := range res.Files {
				exp := "never"
				if f.ExpiresAt != nil {
					exp = time.UnixMilli(*f.ExpiresAt).UTC().Format(time.RFC3339)
				}
				fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", f.ID, f.Size, exp, f.URL)
			}
		})
		return nil
	case "delete", "rm":
		_, pos, err := parseArgs(args, flagSpec{})
		if err != nil {
			return err
		}
		if err := wantArgs(pos, 1, 1, "files delete <id>"); err != nil {
			return err
		}
		if err := cl.do("DELETE", "/files/"+url.PathEscape(pos[0]), nil, nil); err != nil {
			return err
		}
		c.out(map[string]any{"deleted": pos[0]}, func(w io.Writer) {
			fmt.Fprintf(w, "Deleted %s\n", pos[0])
		})
		return nil
	default:
		return usageErr("usage: hoard files [list|delete <id>]")
	}
}
