// landisc-rip copies a physical CD or DVD from a local drive to an image
// that LanDisc serves. It never decrypts CSS or AACS discs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/CraZyP-industries/landisc/internal/rip"
)

func main() {
	os.Exit(run())
}

func run() int {
	dev := flag.String("device", "", "optical drive, for example /dev/sr0 (Linux) or D: (Windows)")
	out := flag.String("o", "", "output image name; .cue/.bin/.sub for CDs, .iso for DVDs")
	retries := flag.Int("retries", 5, "extra attempts for each sector that fails to read")
	sub := flag.Bool("subchannel", true, "save subchannel data to a .sub file when the drive can read it")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: landisc-rip -device <drive> -o <name> [options]\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *dev == "" || *out == "" {
		flag.Usage()
		return 2
	}
	d, err := rip.Open(*dev)
	if err != nil {
		fmt.Fprintln(os.Stderr, "landisc-rip:", err)
		return 1
	}
	defer d.Close()
	res, err := rip.Rip(d, rip.Options{Output: *out, Retries: *retries, Subchannel: *sub, Log: os.Stderr})
	if err != nil {
		fmt.Fprintln(os.Stderr, "landisc-rip:", err)
		if errors.Is(err, rip.ErrProtected) {
			return 3
		}
		return 1
	}
	for _, f := range res.Files {
		fmt.Println("wrote", f)
	}
	fmt.Printf("%s: %d sectors, %d unreadable\n", res.Kind, res.Sectors, len(res.Unreadable))
	if len(res.Unreadable) > 0 {
		fmt.Println("Unreadable sectors are stored so LanDisc reproduces the read error.")
	}
	return 0
}
