#!/bin/sh
# Generates the example's source media in ./media with FFmpeg test sources.
set -eu
cd "$(dirname "$0")"
mkdir -p media
gen() { ffmpeg -v error -y "$@"; }
gen -f lavfi -i "testsrc2=s=1280x720:r=30:d=8" -f lavfi -i "sine=f=330:d=8" -c:v libx264 -pix_fmt yuv420p -c:a aac media/one.mp4
gen -f lavfi -i "mandelbrot=s=1280x720:r=24" -f lavfi -i "sine=f=440:d=8" -t 8 -c:v libx264 -pix_fmt yuv420p -c:a aac media/two.mp4
gen -f lavfi -i "aevalsrc='0.2*sin(2*PI*110*t)*(0.6+0.4*sin(2*PI*2*t))':s=48000:d=20" media/music.wav
gen -f lavfi -i "color=c=orange:s=200x80,format=rgba" -frames:v 1 media/badge.png
