package tkit

// ButtonVariant selects visual emphasis on TButton.
type ButtonVariant uint8

const (
	VariantSecondary ButtonVariant = iota
	VariantPrimary
	VariantDanger
	VariantGhost
)
