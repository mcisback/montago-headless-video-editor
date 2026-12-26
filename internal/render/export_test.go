package render

// SetLimits changes when sequences are divided and returns the old limits.
func SetLimits(pictures, sounds int) (int, int) {
	a, b := maxPictures, maxSounds
	maxPictures, maxSounds = pictures, sounds
	return a, b
}
