// SPDX-License-Identifier: MIT

//go:build unix

package service

import "syscall"

func syscallUmask(mask int) int { return syscall.Umask(mask) }
