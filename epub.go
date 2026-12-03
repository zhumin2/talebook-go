package main

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"path"
	"strings"
)

type epubMeta struct {
	Title       string
	Authors     []string
	Description string
	Language    string
	CoverPath   string
}

type opfPackage struct {
	XMLName  xml.Name `xml:"package"`
	Metadata struct {
		Title       []string `xml:"title"`
		Creator     []string `xml:"creator"`
		Description []string `xml:"description"`
		Language    []string `xml:"language"`
		Meta        []struct {
			Name    string `xml:"name,attr"`
			Content string `xml:"content,attr"`
		} `xml:"meta"`
	} `xml:"metadata"`
	Manifest struct {
		Items []struct {
			ID         string `xml:"id,attr"`
			Href       string `xml:"href,attr"`
			MediaType  string `xml:"media-type,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"item"`
	} `xml:"manifest"`
}

type epubContainer struct {
	XMLName   xml.Name `xml:"container"`
	RootFiles struct {
		RootFile []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfile"`
	} `xml:"rootfiles"`
}

func parseEPUB(filePath string) (epubMeta, error) {
	out := epubMeta{}
	r, err := zip.OpenReader(filePath)
	if err != nil {
		return out, err
	}
	defer r.Close()

	files := map[string]*zip.File{}
	for _, f := range r.File {
		files[f.Name] = f
	}

	opfPath := "OEBPS/content.opf"
	if cf, ok := files["META-INF/container.xml"]; ok {
		rc, err := cf.Open()
		if err == nil {
			var c epubContainer
			if err := xml.NewDecoder(rc).Decode(&c); err == nil && len(c.RootFiles.RootFile) > 0 {
				opfPath = c.RootFiles.RootFile[0].FullPath
			}
			rc.Close()
		}
	}
	of, ok := files[opfPath]
	if !ok {
		for name := range files {
			if strings.HasSuffix(strings.ToLower(name), ".opf") {
				of = files[name]
				opfPath = name
				break
			}
		}
	}
	if of == nil {
		return out, nil
	}
	rc, err := of.Open()
	if err != nil {
		return out, err
	}
	defer rc.Close()
	var pkg opfPackage
	if err := xml.NewDecoder(rc).Decode(&pkg); err != nil {
		return out, err
	}
	if len(pkg.Metadata.Title) > 0 {
		out.Title = strings.TrimSpace(pkg.Metadata.Title[0])
	}
	for _, a := range pkg.Metadata.Creator {
		a = strings.TrimSpace(a)
		if a != "" {
			out.Authors = append(out.Authors, a)
		}
	}
	if len(pkg.Metadata.Description) > 0 {
		out.Description = strings.TrimSpace(pkg.Metadata.Description[0])
	}
	if len(pkg.Metadata.Language) > 0 {
		out.Language = strings.TrimSpace(pkg.Metadata.Language[0])
	}

	coverID := ""
	for _, m := range pkg.Metadata.Meta {
		if strings.EqualFold(m.Name, "cover") {
			coverID = m.Content
		}
	}
	base := path.Dir(opfPath)
	for _, item := range pkg.Manifest.Items {
		isCover := strings.Contains(strings.ToLower(item.Properties), "cover-image") ||
			strings.EqualFold(item.ID, coverID) && coverID != "" ||
			strings.EqualFold(item.ID, "cover")
		if isCover {
			candidate := path.Join(base, item.Href)
			if _, ok := files[candidate]; ok {
				out.CoverPath = candidate
				break
			}
		}
	}
	return out, nil
}

func readEPUBFile(filePath, innerPath string) ([]byte, bool) {
	r, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, false
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == innerPath {
			rc, err := f.Open()
			if err != nil {
				return nil, false
			}
			defer rc.Close()
			// A single Read may return fewer bytes than the ZIP entry size,
			// which produced truncated images and broken covers in clients.
			buf, err := io.ReadAll(rc)
			if err != nil {
				return nil, false
			}
			return buf, true
		}
	}
	return nil, false
}
