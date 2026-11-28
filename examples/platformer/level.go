//go:build linux || windows || js

package main

// The level, top row first (y up: the last row is y = 0). Each cell is
// one world unit.
//
//	#  wall (solid)        =  one-way platform
//	c  coin                C  checkpoint
//	F  finish              P  start
var levelRows = []string{
	"                                                                                          ",
	"                                                                                          ",
	"                                 c c c                                                    ",
	"                                =======                         c c                       ",
	"                     c                                         #####                F     ",
	"              c     ###                     c   c                                  ###    ",
	"    P        ###            c             #######          c                      #####   ",
	"                                  C                       ###     ###            #######  ",
	"##########################   #############   ####################   ####################  ",
	"##########################   #############   ####################   ####################  ",
}

// cell is a level character's world position: column x, row r counted
// from the top.
func cellPos(x, r int) (int, int) { return x, len(levelRows) - 1 - r }
