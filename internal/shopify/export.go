package shopify

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hegarty/shop_backup/internal/catalog"
)

// Export is everything one backup run reads from Shopify.
type Export struct {
	Definitions []catalog.MetafieldDefinition
	Products    []catalog.Product
	// Levels has one entry per variant per location (every location, stocked
	// or not), grouped by variant, locations in creation order — the same
	// shape as Shopify's own inventory export.
	Levels []catalog.InventoryLevel
	// RawProducts holds, per product, the API's own JSON for the product and
	// its variants: the full-fidelity products.jsonl lines.
	RawProducts []json.RawMessage
}

// Page sizes keep each query's *requested* cost under Shopify's 1,000-point
// single-query cap (connections are charged at their `first` size before
// the query runs; unused cost is refunded after).
const (
	productsPerPage = 2
	variantsPerPage = 3
	mediaPerProduct = 25
	metafieldsPer   = 50
	refsPer         = 5
	levelsPerItem   = 25
)

// quantityNames are all inventory states (Shopify's inventory-states guide).
var quantityNames = []string{"incoming", "on_hand", "available", "committed", "reserved", "damaged", "safety_stock", "quality_control"}

const pageInfoFields = `pageInfo { hasNextPage endCursor }`

const queryDefinitions = `query Definitions($after: String) {
  metafieldDefinitions(ownerType: PRODUCT, first: 250, after: $after) {
    nodes { name namespace key type { name } }
    ` + pageInfoFields + `
  }
}`

// includeLegacy: true so fulfillment-service locations (e.g. Shopify
// Collective partners) are listed, as in Shopify's own inventory export.
// Verify against a live export: the location set must match.
const queryLocations = `query Locations($after: String) {
  locations(first: 250, after: $after, includeLegacy: true) {
    nodes { id legacyResourceId name }
    ` + pageInfoFields + `
  }
}`

var queryProducts = fmt.Sprintf(`query Products($after: String) {
  products(first: %d, after: $after, sortKey: ID) {
    nodes {
      id handle title descriptionHtml vendor productType tags status isGiftCard onlineStoreUrl
      seo { title description }
      category { fullName }
      options(first: 3) { name }
      media(first: %d) {
        nodes { mediaContentType ... on MediaImage { alt image { url } } }
        pageInfo { hasNextPage }
      }
      metafields(first: %d) {
        nodes {
          namespace key type value
          reference { ...RefHandle }
          references(first: %d) { nodes { ...RefHandle } pageInfo { hasNextPage } }
        }
        pageInfo { hasNextPage }
      }
    }
    %s
  }
}
fragment RefHandle on MetafieldReference {
  ... on Metaobject { handle }
  ... on Product { handle }
  ... on Collection { handle }
}`, productsPerPage, mediaPerProduct, metafieldsPer, refsPer, pageInfoFields)

var queryVariants = fmt.Sprintf(`query Variants($after: String) {
  productVariants(first: %d, after: $after) {
    nodes {
      id position
      product { id }
      selectedOptions { name value }
      sku price compareAtPrice taxable inventoryPolicy
      barcodes(first: 20) { nodes { type value } }
      media(first: 1) { nodes { ... on MediaImage { image { url } } } }
      unitPriceMeasurement { quantityValue quantityUnit referenceValue referenceUnit }
      inventoryItem {
        tracked requiresShipping harmonizedSystemCode countryCodeOfOrigin
        unitCost { amount }
        measurement { weight { value unit } }
        inventoryLevels(first: %d) {
          nodes { location { id } quantities(names: %s) { name quantity } }
          pageInfo { hasNextPage }
        }
      }
    }
    %s
  }
}`, variantsPerPage, levelsPerItem, graphqlStrings(quantityNames), pageInfoFields)

// csvSupportsType reports whether Shopify's product CSV has a column for a
// metafield definition of this type. Checked against the store's own
// export (2026-12-01): a "rating" definition (reviews.rating) had no column,
// while its "number_integer" sibling (reviews.rating_count) did. The
// full-fidelity JSONL keeps every metafield regardless.
func csvSupportsType(t string) bool {
	return t != "rating" && t != "list.rating"
}

func graphqlStrings(ss []string) string {
	b, _ := json.Marshal(ss)
	return string(b)
}

type pageInfo struct {
	HasNextPage bool    `json:"hasNextPage"`
	EndCursor   *string `json:"endCursor"`
}

type refHandle struct {
	Handle string `json:"handle"`
}

type productNode struct {
	ID              string   `json:"id"`
	Handle          string   `json:"handle"`
	Title           string   `json:"title"`
	DescriptionHTML string   `json:"descriptionHtml"`
	Vendor          string   `json:"vendor"`
	ProductType     string   `json:"productType"`
	Tags            []string `json:"tags"`
	Status          string   `json:"status"`
	IsGiftCard      bool     `json:"isGiftCard"`
	OnlineStoreURL  *string  `json:"onlineStoreUrl"`
	SEO             struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
	} `json:"seo"`
	Category *struct {
		FullName string `json:"fullName"`
	} `json:"category"`
	Options []struct {
		Name string `json:"name"`
	} `json:"options"`
	Media struct {
		Nodes []struct {
			MediaContentType string  `json:"mediaContentType"`
			Alt              *string `json:"alt"`
			Image            *struct {
				URL string `json:"url"`
			} `json:"image"`
		} `json:"nodes"`
		PageInfo pageInfo `json:"pageInfo"`
	} `json:"media"`
	Metafields struct {
		Nodes []struct {
			Namespace  string     `json:"namespace"`
			Key        string     `json:"key"`
			Type       string     `json:"type"`
			Value      string     `json:"value"`
			Reference  *refHandle `json:"reference"`
			References *struct {
				Nodes    []*refHandle `json:"nodes"`
				PageInfo pageInfo     `json:"pageInfo"`
			} `json:"references"`
		} `json:"nodes"`
		PageInfo pageInfo `json:"pageInfo"`
	} `json:"metafields"`
}

type variantNode struct {
	ID       string `json:"id"`
	Position int    `json:"position"`
	Product  struct {
		ID string `json:"id"`
	} `json:"product"`
	SelectedOptions []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"selectedOptions"`
	SKU             *string `json:"sku"`
	Price           string  `json:"price"`
	CompareAtPrice  *string `json:"compareAtPrice"`
	Taxable         bool    `json:"taxable"`
	InventoryPolicy string  `json:"inventoryPolicy"`
	Barcodes        struct {
		Nodes []struct {
			Type  *string `json:"type"`
			Value string  `json:"value"`
		} `json:"nodes"`
	} `json:"barcodes"`
	Media struct {
		Nodes []struct {
			Image *struct {
				URL string `json:"url"`
			} `json:"image"`
		} `json:"nodes"`
	} `json:"media"`
	UnitPriceMeasurement *struct {
		QuantityValue  float64 `json:"quantityValue"`
		QuantityUnit   *string `json:"quantityUnit"`
		ReferenceValue int     `json:"referenceValue"`
		ReferenceUnit  *string `json:"referenceUnit"`
	} `json:"unitPriceMeasurement"`
	InventoryItem struct {
		Tracked              bool    `json:"tracked"`
		RequiresShipping     bool    `json:"requiresShipping"`
		HarmonizedSystemCode *string `json:"harmonizedSystemCode"`
		CountryCodeOfOrigin  *string `json:"countryCodeOfOrigin"`
		UnitCost             *struct {
			Amount string `json:"amount"`
		} `json:"unitCost"`
		Measurement struct {
			Weight *struct {
				Value float64 `json:"value"`
				Unit  string  `json:"unit"`
			} `json:"weight"`
		} `json:"measurement"`
		InventoryLevels struct {
			Nodes []struct {
				Location struct {
					ID string `json:"id"`
				} `json:"location"`
				Quantities []struct {
					Name     string `json:"name"`
					Quantity int    `json:"quantity"`
				} `json:"quantities"`
			} `json:"nodes"`
			PageInfo pageInfo `json:"pageInfo"`
		} `json:"inventoryLevels"`
	} `json:"inventoryItem"`
}

type location struct {
	ID               string `json:"id"`
	LegacyResourceID string `json:"legacyResourceId"`
	Name             string `json:"name"`
}

// paginate runs query page by page, passing each page's connection to fn.
func paginate(ctx context.Context, c *Client, query, field string, fn func(nodes []json.RawMessage) error) error {
	var after *string
	for {
		var data map[string]struct {
			Nodes    []json.RawMessage `json:"nodes"`
			PageInfo pageInfo          `json:"pageInfo"`
		}
		vars := map[string]any{}
		if after != nil {
			vars["after"] = *after
		}
		if err := c.Query(ctx, query, vars, &data); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		conn, ok := data[field]
		if !ok {
			return fmt.Errorf("%s: missing from response", field)
		}
		if err := fn(conn.Nodes); err != nil {
			return err
		}
		if !conn.PageInfo.HasNextPage || conn.PageInfo.EndCursor == nil {
			return nil
		}
		after = conn.PageInfo.EndCursor
	}
}

func decodeAll[T any](nodes []json.RawMessage) ([]T, error) {
	out := make([]T, len(nodes))
	for i, n := range nodes {
		if err := json.Unmarshal(n, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Fetch reads metafield definitions, locations, products and variants and
// assembles the catalog. It fails rather than truncate: if a product has
// more media, metafields or references than one page holds, the backup
// errors so the gap is fixed instead of silently missing data.
func (c *Client) Fetch(ctx context.Context) (*Export, error) {
	ex := &Export{}

	err := paginate(ctx, c, queryDefinitions, "metafieldDefinitions", func(nodes []json.RawMessage) error {
		defs, err := decodeAll[struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
			Key       string `json:"key"`
			Type      struct {
				Name string `json:"name"`
			} `json:"type"`
		}](nodes)
		for _, d := range defs {
			if !csvSupportsType(d.Type.Name) {
				continue
			}
			ex.Definitions = append(ex.Definitions, catalog.MetafieldDefinition{Name: d.Name, Namespace: d.Namespace, Key: d.Key, Type: d.Type.Name})
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	var locs []location
	if err := paginate(ctx, c, queryLocations, "locations", func(nodes []json.RawMessage) error {
		page, err := decodeAll[location](nodes)
		locs = append(locs, page...)
		return err
	}); err != nil {
		return nil, err
	}
	if err := sortLocations(locs); err != nil {
		return nil, err
	}

	var products []productNode
	rawProducts := map[string]json.RawMessage{}
	if err := paginate(ctx, c, queryProducts, "products", func(nodes []json.RawMessage) error {
		page, err := decodeAll[productNode](nodes)
		for i, p := range page {
			rawProducts[p.ID] = nodes[i]
		}
		products = append(products, page...)
		return err
	}); err != nil {
		return nil, err
	}

	variantsByProduct := map[string][]variantNode{}
	rawVariants := map[string][]json.RawMessage{}
	if err := paginate(ctx, c, queryVariants, "productVariants", func(nodes []json.RawMessage) error {
		page, err := decodeAll[variantNode](nodes)
		for i, v := range page {
			variantsByProduct[v.Product.ID] = append(variantsByProduct[v.Product.ID], v)
			rawVariants[v.Product.ID] = append(rawVariants[v.Product.ID], nodes[i])
		}
		return err
	}); err != nil {
		return nil, err
	}

	for _, p := range products {
		vs := variantsByProduct[p.ID]
		sort.SliceStable(vs, func(i, j int) bool { return vs[i].Position < vs[j].Position })
		cp, err := mapProduct(p, vs)
		if err != nil {
			return nil, err
		}
		ex.Products = append(ex.Products, cp)
		levels, err := mapLevels(cp, vs, locs)
		if err != nil {
			return nil, err
		}
		ex.Levels = append(ex.Levels, levels...)

		line, err := json.Marshal(struct {
			Product  json.RawMessage   `json:"product"`
			Variants []json.RawMessage `json:"variants"`
		}{rawProducts[p.ID], rawVariants[p.ID]})
		if err != nil {
			return nil, err
		}
		ex.RawProducts = append(ex.RawProducts, line)
	}
	return ex, nil
}

// sortLocations orders locations by creation (numeric legacy ID), which is
// the order Shopify's inventory export uses.
func sortLocations(locs []location) error {
	ids := make(map[string]uint64, len(locs))
	for _, l := range locs {
		n, err := strconv.ParseUint(l.LegacyResourceID, 10, 64)
		if err != nil {
			return fmt.Errorf("location %q: bad legacyResourceId %q", l.Name, l.LegacyResourceID)
		}
		ids[l.ID] = n
	}
	sort.SliceStable(locs, func(i, j int) bool { return ids[locs[i].ID] < ids[locs[j].ID] })
	return nil
}

func mapProduct(p productNode, vs []variantNode) (catalog.Product, error) {
	if p.Media.PageInfo.HasNextPage {
		return catalog.Product{}, fmt.Errorf("product %q has more than %d media; not supported yet", p.Handle, mediaPerProduct)
	}
	if p.Metafields.PageInfo.HasNextPage {
		return catalog.Product{}, fmt.Errorf("product %q has more than %d metafields; not supported yet", p.Handle, metafieldsPer)
	}
	cp := catalog.Product{
		Handle:          p.Handle,
		Title:           p.Title,
		DescriptionHTML: p.DescriptionHTML,
		Vendor:          p.Vendor,
		ProductType:     p.ProductType,
		Tags:            p.Tags,
		// onlineStoreUrl is null when the product isn't published to the
		// Online Store sales channel.
		Published:      p.OnlineStoreURL != nil,
		Status:         strings.ToLower(p.Status),
		IsGiftCard:     p.IsGiftCard,
		SEOTitle:       deref(p.SEO.Title),
		SEODescription: deref(p.SEO.Description),
		Metafields:     map[string]catalog.Metafield{},
	}
	if p.Category != nil {
		cp.Category = p.Category.FullName
	}
	for _, o := range p.Options {
		cp.Options = append(cp.Options, catalog.Option{Name: o.Name})
	}
	for _, m := range p.Media.Nodes {
		if m.MediaContentType != "IMAGE" || m.Image == nil {
			continue // video/3D aren't in the product CSV; JSONL keeps them
		}
		cp.Images = append(cp.Images, catalog.Image{URL: m.Image.URL, AltText: deref(m.Alt)})
	}
	for _, m := range p.Metafields.Nodes {
		mf := catalog.Metafield{Type: m.Type, Value: m.Value}
		if strings.HasSuffix(m.Type, "_reference") && !strings.HasPrefix(m.Type, "list.") {
			if m.Reference == nil || m.Reference.Handle == "" {
				return catalog.Product{}, fmt.Errorf("product %q metafield %s.%s: the referenced object came back empty; does the app have read_metaobjects?", p.Handle, m.Namespace, m.Key)
			}
			mf.ReferenceHandles = []string{m.Reference.Handle}
		}
		if m.References != nil {
			if m.References.PageInfo.HasNextPage {
				return catalog.Product{}, fmt.Errorf("product %q metafield %s.%s has more than %d references; not supported yet", p.Handle, m.Namespace, m.Key, refsPer)
			}
			for _, r := range m.References.Nodes {
				// A null node means the token can't read the referenced
				// object (taxonomy values are metaobjects: read_metaobjects).
				// Writing blanks would silently lose the value on restore.
				if r == nil || r.Handle == "" {
					return catalog.Product{}, fmt.Errorf("product %q metafield %s.%s: a referenced object came back empty; does the app have read_metaobjects?", p.Handle, m.Namespace, m.Key)
				}
				mf.ReferenceHandles = append(mf.ReferenceHandles, r.Handle)
			}
		}
		cp.Metafields[m.Namespace+"."+m.Key] = mf
	}
	for _, v := range vs {
		cv, err := mapVariant(cp, v)
		if err != nil {
			return catalog.Product{}, fmt.Errorf("product %q: %w", p.Handle, err)
		}
		cp.Variants = append(cp.Variants, cv)
	}
	return cp, nil
}

func mapVariant(p catalog.Product, v variantNode) (catalog.Variant, error) {
	byName := map[string]string{}
	for _, so := range v.SelectedOptions {
		byName[so.Name] = so.Value
	}
	cv := catalog.Variant{
		SKU:             deref(v.SKU),
		Price:           v.Price,
		CompareAtPrice:  deref(v.CompareAtPrice),
		Taxable:         v.Taxable,
		InventoryPolicy: strings.ToLower(v.InventoryPolicy),
		// No API field exists for the CSV's fulfillment service; every
		// variant in this store's export says "manual".
		FulfillmentService: "manual",
	}
	for _, o := range p.Options {
		cv.OptionValues = append(cv.OptionValues, byName[o.Name])
	}
	var barcodes []string
	for _, b := range v.Barcodes.Nodes {
		if b.Type != nil && *b.Type != "" {
			barcodes = append(barcodes, strings.ToLower(*b.Type)+":"+b.Value)
		} else {
			barcodes = append(barcodes, b.Value)
		}
	}
	cv.Barcode = strings.Join(barcodes, "; ")
	if len(v.Media.Nodes) > 0 && v.Media.Nodes[0].Image != nil {
		cv.ImageURL = v.Media.Nodes[0].Image.URL
	}
	// The API returns {quantityValue: 0, quantityUnit: null, ...} rather than
	// null when no unit price is set; Shopify's export writes blanks then.
	if u := v.UnitPriceMeasurement; u != nil && (u.QuantityUnit != nil || u.ReferenceUnit != nil) {
		cv.UnitPrice = &catalog.UnitPriceMeasurement{
			TotalMeasure:     strconv.FormatFloat(u.QuantityValue, 'f', -1, 64),
			TotalMeasureUnit: strings.ToLower(deref(u.QuantityUnit)),
			BaseMeasure:      strconv.Itoa(u.ReferenceValue),
			BaseMeasureUnit:  strings.ToLower(deref(u.ReferenceUnit)),
		}
	}
	ii := v.InventoryItem
	cv.InventoryItem = catalog.InventoryItem{
		Tracked:              ii.Tracked,
		RequiresShipping:     ii.RequiresShipping,
		HarmonizedSystemCode: deref(ii.HarmonizedSystemCode),
		CountryCodeOfOrigin:  deref(ii.CountryCodeOfOrigin),
	}
	if ii.UnitCost != nil {
		cv.InventoryItem.UnitCost = ii.UnitCost.Amount
	}
	if w := ii.Measurement.Weight; w != nil {
		unit := catalog.WeightUnit(w.Unit)
		switch unit {
		case catalog.Grams, catalog.Kilograms, catalog.Ounces, catalog.Pounds:
		default:
			return catalog.Variant{}, fmt.Errorf("variant %q: unknown weight unit %q", cv.SKU, w.Unit)
		}
		cv.InventoryItem.Weight = &catalog.Weight{Value: w.Value, Unit: unit}
	}
	if ii.InventoryLevels.PageInfo.HasNextPage {
		return catalog.Variant{}, fmt.Errorf("variant %q has more than %d inventory levels; not supported yet", cv.SKU, levelsPerItem)
	}
	return cv, nil
}

// mapLevels returns one level per variant per location, in location order;
// locations without a level are "not stocked".
func mapLevels(p catalog.Product, vs []variantNode, locs []location) ([]catalog.InventoryLevel, error) {
	names := make([]string, len(p.Options))
	for i, o := range p.Options {
		names[i] = o.Name
	}
	var out []catalog.InventoryLevel
	for i, v := range vs {
		stocked := map[string]map[string]int{}
		for _, l := range v.InventoryItem.InventoryLevels.Nodes {
			q := map[string]int{}
			for _, x := range l.Quantities {
				q[x.Name] = x.Quantity
			}
			stocked[l.Location.ID] = q
		}
		cv := p.Variants[i]
		for _, loc := range locs {
			lvl := catalog.InventoryLevel{
				ProductHandle: p.Handle, ProductTitle: p.Title,
				OptionNames: names, OptionValues: cv.OptionValues,
				SKU: cv.SKU, HSCode: cv.InventoryItem.HarmonizedSystemCode, COO: cv.InventoryItem.CountryCodeOfOrigin,
				Location: loc.Name,
			}
			if q, ok := stocked[loc.ID]; ok {
				lvl.Stocked, lvl.Quantities = true, q
			}
			out = append(out, lvl)
		}
		delete(stocked, "")
		for id := range stocked {
			if !hasLocation(locs, id) {
				return nil, fmt.Errorf("variant %q is stocked at location %s, which the locations query didn't return", cv.SKU, id)
			}
		}
	}
	return out, nil
}

func hasLocation(locs []location, id string) bool {
	for _, l := range locs {
		if l.ID == id {
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
