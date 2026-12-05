package directpost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // PNG slides are read to become Instagram's JPEG
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// An image post or carousel from a week-plan item, on the platforms'
// own APIs, ported from a project's production scripts:
//
//   - Facebook: one image is POST /{page}/photos with its message; more, or
//     a scheduled post, are unpublished photos (alt_text_custom is
//     settable only at upload) then POST /{page}/feed with attached_media.
//   - Instagram takes only a JPEG at a public URL: each image goes up as an
//     unpublished page photo and Instagram gets its CDN address; a
//     container per slide (each with its alt_text), a CAROUSEL container
//     for more than one, FINISHED, media_publish.
//   - Pinterest: one image_base64 pin, or a multiple_image_base64 carousel
//     pin (2-5 images); the board is found by name and never created.

// PublishItem posts it on c's platform. schedule has Facebook publish it
// at it.At; the other platforms can't schedule.
func (c *Client) PublishItem(ctx context.Context, it Item, schedule bool) (Result, error) {
	holds, _ := ItemProblems(c.Platform, it, c.Account)
	if len(holds) > 0 {
		return Result{}, fmt.Errorf("%s: not sent: %s", c.Platform, strings.Join(holds, "; "))
	}
	if schedule && Network(c.Platform) != Facebook {
		return Result{}, fmt.Errorf("%s: not sent: only Facebook schedules", c.Platform)
	}
	switch Network(c.Platform) {
	case Facebook:
		return c.postFacebook(ctx, it, schedule)
	case Instagram:
		return c.postInstagram(ctx, it)
	case Pinterest:
		return c.postPinterest(ctx, it)
	}
	return Result{}, fmt.Errorf("publish --item: %s posts no images (facebook, instagram and pinterest do)", c.Platform)
}

// PreflightItem is the read-only calls a dry run of an item makes:
// Instagram's daily quota, Pinterest's board.
func (c *Client) PreflightItem(ctx context.Context, it Item) ([]string, error) {
	switch Network(c.Platform) {
	case Instagram:
		q, err := c.instagramQuota(ctx)
		if err != nil {
			return nil, err
		}
		return []string{q.String()}, nil
	case Pinterest:
		b, err := c.pinterestBoard(ctx, c.itemBoard(it))
		if err != nil {
			return nil, err
		}
		return []string{fmt.Sprintf("pinterest: board %q found", b.Name)}, nil
	}
	return nil, nil
}

func (c *Client) itemBoard(it Item) string {
	if it.Board != "" {
		return it.Board
	}
	return c.account(AccountBoard)
}

func imageType(file string) string {
	if strings.HasSuffix(strings.ToLower(file), ".png") {
		return "image/png"
	}
	return "image/jpeg"
}

// ToJPEG is the image as JPEG bytes: a JPEG as it is, a PNG flattened on
// white (Instagram takes no transparency) at quality 92.
func ToJPEG(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if imageType(file) == "image/jpeg" {
		return data, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: not a readable image: %v", filepath.Base(file), err)
	}
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// photoForm is a /photos upload: the fields in name order, then the image
// as source with its file name.
func photoForm(name, ctype string, data []byte, fields map[string]string) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		if v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		_ = w.WriteField(k, fields[k])
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="source"; filename=%q`, name))
	h.Set("Content-Type", ctype)
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// pagePhoto uploads one image to the page: published, or unpublished and
// temporary for a feed post or Instagram. It returns the photo's id and,
// for a published one, its post's.
func (c *Client) pagePhoto(ctx context.Context, name, ctype string, data []byte, fields map[string]string, step string) (id, post string, err error) {
	page := c.account(AccountPageID)
	all := map[string]string{"access_token": c.secret(MetaPageToken)}
	for k, v := range fields {
		all[k] = v
	}
	body, form, err := photoForm(name, ctype, data, all)
	if err != nil {
		return "", "", fmt.Errorf("%s: %s: %v", c.Platform, step, err)
	}
	c.step("%s: uploading %s (%d bytes)", Network(c.Platform), name, len(data))
	req, err := newRequest(ctx, http.MethodPost, c.Hosts.Graph+"/"+url.PathEscape(page)+"/photos", body)
	if err != nil {
		return "", "", c.fail(step, 0, "", err.Error(), "", "")
	}
	req.Header.Set("Content-Type", form)
	var r struct {
		ID     string `json:"id"`
		PostID string `json:"post_id"`
	}
	if err := c.metaDo(req, step, &r); err != nil {
		return "", "", err
	}
	if r.ID == "" {
		return "", "", c.fail(step, 0, "", "the answer has no photo id", "", "")
	}
	return r.ID, r.PostID, nil
}

func (c *Client) metaPermalink(ctx context.Context, id, field, fallback string, res *Result) {
	var link map[string]string
	if err := c.graphGet(ctx, c.Hosts.Graph, "/"+url.PathEscape(id), url.Values{"fields": {field}}, "permalink", &link); err != nil {
		res.Notes = append(res.Notes, "published; its link could not be read: "+err.Error())
		res.URL = fallback
		return
	}
	res.URL = fallback
	if u := link[field]; u != "" {
		res.URL = absFacebook(u)
	}
}

// ---------- Facebook ----------

func (c *Client) postFacebook(ctx context.Context, it Item, schedule bool) (Result, error) {
	if c.account(AccountPageID) == "" || c.secret(MetaPageToken) == "" {
		return Result{}, fmt.Errorf("%s: needs account: page_id and %s", c.Platform, MetaPageToken)
	}
	if len(it.Images) == 1 && !schedule {
		data, err := os.ReadFile(it.Images[0])
		if err != nil {
			return Result{}, fmt.Errorf("%s: %v", c.Platform, err)
		}
		photo, post, err := c.pagePhoto(ctx, filepath.Base(it.Images[0]), imageType(it.Images[0]), data,
			map[string]string{"message": it.Text, "alt_text_custom": it.Alts[0]}, "post with image")
		if err != nil {
			return Result{}, err
		}
		id := post
		if id == "" {
			id = photo
		}
		res := Result{ID: id}
		c.metaPermalink(ctx, id, "permalink_url", "https://www.facebook.com/"+id, &res)
		return res, nil
	}
	var media []string
	for i, f := range it.Images {
		data, err := os.ReadFile(f)
		if err != nil {
			return Result{}, fmt.Errorf("%s: %v", c.Platform, err)
		}
		id, _, err := c.pagePhoto(ctx, filepath.Base(f), imageType(f), data,
			map[string]string{"published": "false", "temporary": "true", "alt_text_custom": it.Alts[i]}, fmt.Sprintf("image %d upload", i+1))
		if err != nil {
			return Result{}, err
		}
		media = append(media, id)
	}
	form := url.Values{"message": {it.Text}}
	if len(media) == 0 && it.Link != "" {
		form.Set("link", it.Link)
	}
	for i, m := range media {
		b, _ := json.Marshal(map[string]string{"media_fbid": m})
		form.Set(fmt.Sprintf("attached_media[%d]", i), string(b))
	}
	if schedule {
		form.Set("published", "false")
		form.Set("scheduled_publish_time", strconv.FormatInt(it.At.Unix(), 10))
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := c.graphPost(ctx, c.Hosts.Graph, "/"+url.PathEscape(c.account(AccountPageID))+"/feed", form, "post", &r); err != nil {
		return Result{}, err
	}
	if r.ID == "" {
		return Result{}, c.fail("post", 0, "", "the answer has no post id", "", "")
	}
	res := Result{ID: r.ID}
	if schedule {
		res.Scheduled = it.At
	}
	c.metaPermalink(ctx, r.ID, "permalink_url", "https://www.facebook.com/"+r.ID, &res)
	return res, nil
}

// ---------- Instagram ----------

// instagramImageURL puts the image up as an unpublished page photo and
// returns the widest of the addresses Facebook serves it at.
func (c *Client) instagramImageURL(ctx context.Context, file string, n int) (string, error) {
	data, err := ToJPEG(file)
	if err != nil {
		return "", fmt.Errorf("%s: %v", c.Platform, err)
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)) + ".jpg"
	id, _, err := c.pagePhoto(ctx, name, "image/jpeg", data, map[string]string{"published": "false", "temporary": "true"}, fmt.Sprintf("image %d upload", n))
	if err != nil {
		return "", err
	}
	var r struct {
		Images []struct {
			Source string `json:"source"`
			Width  int    `json:"width"`
		} `json:"images"`
	}
	if err := c.graphGet(ctx, c.Hosts.Graph, "/"+url.PathEscape(id), url.Values{"fields": {"images"}}, "image address", &r); err != nil {
		return "", err
	}
	best, width := "", -1
	for _, im := range r.Images {
		if im.Source != "" && im.Width > width {
			best, width = im.Source, im.Width
		}
	}
	if best == "" {
		return "", c.fail("image address", 0, "", "Facebook gave no address for the uploaded image", "", "")
	}
	return best, nil
}

func (c *Client) postInstagram(ctx context.Context, it Item) (Result, error) {
	ig, page := c.account(AccountIGUserID), c.account(AccountPageID)
	if ig == "" || page == "" || c.secret(MetaPageToken) == "" {
		return Result{}, fmt.Errorf("%s: an image post needs account: ig_user_id and page_id (images go up as unpublished page photos) and %s", c.Platform, MetaPageToken)
	}
	q, err := c.instagramQuota(ctx)
	if err != nil {
		return Result{}, err
	}
	if q.Full() {
		return Result{}, c.fail("publishing limit", 0, "", fmt.Sprintf("%d of %d posts by API used in the last 24 hours", q.Used, q.Total), "rate limit: try again tomorrow", KindRate)
	}
	var children []string
	for i, f := range it.Images {
		u, err := c.instagramImageURL(ctx, f, i+1)
		if err != nil {
			return Result{}, err
		}
		form := url.Values{"image_url": {u}, "alt_text": {it.Alts[i]}}
		if it.Carousel() {
			form.Set("is_carousel_item", "true")
		} else {
			form.Set("caption", it.Text)
		}
		var box struct {
			ID string `json:"id"`
		}
		if err := c.graphPost(ctx, c.Hosts.Graph, "/"+url.PathEscape(ig)+"/media", form, fmt.Sprintf("image %d container", i+1), &box); err != nil {
			return Result{}, err
		}
		if box.ID == "" {
			return Result{}, c.fail("image container", 0, "", "the answer has no container id", "", "")
		}
		children = append(children, box.ID)
	}
	creation := children[0]
	if it.Carousel() {
		for _, ch := range children {
			if err := c.instagramWait(ctx, ch); err != nil {
				return Result{}, err
			}
		}
		var box struct {
			ID string `json:"id"`
		}
		form := url.Values{"media_type": {"CAROUSEL"}, "children": {strings.Join(children, ",")}, "caption": {it.Text}}
		if err := c.graphPost(ctx, c.Hosts.Graph, "/"+url.PathEscape(ig)+"/media", form, "carousel container", &box); err != nil {
			return Result{}, err
		}
		if box.ID == "" {
			return Result{}, c.fail("carousel container", 0, "", "the answer has no container id", "", "")
		}
		creation = box.ID
	}
	if err := c.instagramWait(ctx, creation); err != nil {
		return Result{}, err
	}
	var pub struct {
		ID string `json:"id"`
	}
	if err := c.graphPost(ctx, c.Hosts.Graph, "/"+url.PathEscape(ig)+"/media_publish", url.Values{"creation_id": {creation}}, "publish", &pub); err != nil {
		return Result{}, err
	}
	res := Result{ID: pub.ID}
	c.metaPermalink(ctx, pub.ID, "permalink", "https://www.instagram.com/", &res)
	return res, nil
}

// ---------- Pinterest ----------

func (c *Client) postPinterest(ctx context.Context, it Item) (Result, error) {
	if c.secret(PinterestToken) == "" {
		return Result{}, fmt.Errorf("%s: needs %s", c.Platform, PinterestToken)
	}
	board, err := c.pinterestBoard(ctx, c.itemBoard(it))
	if err != nil {
		return Result{}, err
	}
	var src map[string]any
	var notes []string
	if it.Carousel() {
		var items []map[string]string
		for _, f := range it.Images {
			data, err := os.ReadFile(f)
			if err != nil {
				return Result{}, fmt.Errorf("%s: %v", c.Platform, err)
			}
			items = append(items, map[string]string{"content_type": imageType(f), "data": base64.StdEncoding.EncodeToString(data)})
		}
		src = map[string]any{"source_type": "multiple_image_base64", "items": items}
		notes = append(notes, "Pinterest takes one alt text per pin: slide 1's went with it")
	} else {
		data, err := os.ReadFile(it.Images[0])
		if err != nil {
			return Result{}, fmt.Errorf("%s: %v", c.Platform, err)
		}
		src = map[string]any{"source_type": "image_base64", "content_type": imageType(it.Images[0]), "data": base64.StdEncoding.EncodeToString(data)}
	}
	pin := map[string]any{"board_id": board.ID, "title": it.Title, "description": it.Text, "alt_text": it.Alts[0], "media_source": src}
	if it.Link != "" {
		pin["link"] = it.Link
	}
	c.step("pinterest: pinning %d image(s) to board %q", len(it.Images), board.Name)
	var r struct {
		ID string `json:"id"`
	}
	if err := c.pinterestCall(ctx, http.MethodPost, "/pins", pin, "pin", &r); err != nil {
		return Result{}, err
	}
	if r.ID == "" {
		return Result{}, c.fail("pin", 0, "", "the answer has no pin id", "", "")
	}
	return Result{ID: r.ID, URL: "https://www.pinterest.com/pin/" + url.PathEscape(r.ID) + "/", Notes: notes}, nil
}
