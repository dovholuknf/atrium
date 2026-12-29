// Package nowindow stops a child process flashing a console window on the operator's desktop. The hub and the rooms
// have no console, so a console child they start gets a new one.
//
// CREATE_NO_WINDOW stops the console being allocated. HideWindow alone is too late.
//
// It covers the child and not its children: anything a hidden `pwsh` script starts allocates its own console.
//
// Do not use it for a window somebody asked for, a pty child, or a process detached with its own console.
package nowindow
