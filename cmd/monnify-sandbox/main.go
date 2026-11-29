// Command monnify-sandbox exercises the checkout adapter without NetCore data.
// It is hard-wired to Monnify TEST and must never receive live credentials.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/netcore-isp/netcore/internal/payments"
)

func main() {
	operation := flag.String("operation", "", "init or verify")
	email := flag.String("email", "", "sandbox customer email")
	callback := flag.String("callback", "", "HTTPS callback URL")
	amount := flag.Int64("amount-kobo", 0, "sandbox amount in kobo")
	reference := flag.String("reference", "", "reference from init, for verify")
	flag.Parse()
	if err := run(*operation, *email, *callback, *amount, *reference); err != nil {
		fmt.Fprintln(os.Stderr, "sandbox test failed:", err)
		os.Exit(1)
	}
}

func run(operation, email, callback string, amount int64, reference string) error {
	api, secret, contract := os.Getenv("MONNIFY_SANDBOX_API_KEY"), os.Getenv("MONNIFY_SANDBOX_SECRET_KEY"), os.Getenv("MONNIFY_SANDBOX_CONTRACT_CODE")
	if api == "" || secret == "" || contract == "" {
		return fmt.Errorf("sandbox credentials must be provided through environment variables")
	}
	gateway, err := payments.NewMonnifyGateway(api, secret, contract, "TEST", nil)
	if err != nil {
		return fmt.Errorf("invalid sandbox configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch strings.ToLower(strings.TrimSpace(operation)) {
	case "init":
		if amount < 1 || amount > 1000000 || strings.TrimSpace(email) == "" || strings.TrimSpace(callback) == "" {
			return fmt.Errorf("init requires email, HTTPS callback, and amount between 1 and 1000000 kobo")
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return fmt.Errorf("cannot create reference")
		}
		ref := "pay-" + hex.EncodeToString(nonce[:])
		checkout, err := gateway.Initialize(ctx, payments.GatewayInitialization{Reference: ref, AmountMinor: amount, Currency: "NGN", CustomerEmail: email, CallbackURL: callback})
		if err != nil {
			return fmt.Errorf("sandbox checkout initialization unavailable")
		}
		fmt.Printf("Reference: %s\nCheckout URL (keep private): %s\nExpected amount: %d kobo\n", ref, checkout.AuthorizationURL, amount)
	case "verify":
		if strings.TrimSpace(reference) == "" || amount < 1 || amount > 1000000 {
			return fmt.Errorf("verify requires the reference and original amount in kobo")
		}
		result, err := gateway.Verify(ctx, reference)
		if err != nil {
			return fmt.Errorf("sandbox transaction verification unavailable")
		}
		if result.Status != payments.StatusSuccess {
			fmt.Println("Payment is not confirmed as paid.")
			return nil
		}
		if result.AmountMinor != amount || result.Currency != "NGN" {
			return fmt.Errorf("verified amount or currency does not match the requested test")
		}
		fmt.Printf("Confirmed paid: %d kobo %s at %s\n", result.AmountMinor, result.Currency, result.VerifiedAt.Format(time.RFC3339))
	default:
		return fmt.Errorf("operation must be init or verify")
	}
	return nil
}
