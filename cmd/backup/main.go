// Command backup takes the daily Shopify backup for one tenant and writes it
// to S3 (layout: internal/snapshot). It runs outside EKS - scheduled by
// EventBridge Scheduler - so backups continue while the cluster is torn down.
//
// Not implemented yet: this is the repo scaffold. See README.md for the
// design and the build order.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "shop_backup: not implemented yet - see README.md")
	os.Exit(1)
}
