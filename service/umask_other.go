// SPDX-License-Identifier: MIT

//go:build !unix

package service

func syscallUmask(int) int { return 0 }
