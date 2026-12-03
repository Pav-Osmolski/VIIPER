# DualShock 3 USB output

Add a `dualshock3` device through the normal VIIPER management API. Its
USB identity is `054c:0268` for hosts that match the DualShock 3 protocol
by VID and PID. Each virtual device has a generated serial and a local
identity for the USB feature probe.

The input stream accepts complete 49-byte USB input reports with report
ID 1. The four stick axes are bytes 6–9. Bytes 14–25 carry D-pad up,
right, down and left, L2, R2, L1, R1, Triangle, Circle, Cross and Square.
Each channel has a range of 0–255. Clients should keep the corresponding
digital bit in bytes 2 or 3 in sync with the pressure value. When the
stream disconnects, the next host read returns the neutral state.

The HID interrupt IN endpoint presents the current input report. The
short F2 feature query returns the virtual identity, while the extended
F2 query prefixes the same input report with F2 for Windows DS3 clients.
F5 supplies the USB activation reply. Rumble output from the interrupt
OUT endpoint or a HID output control request returns two bytes to the
VIIPER client, heavy motor followed by light motor. Finite motor durations
expire automatically.

Protocol references include the USB activation and report handling in
[Linux hid-sony](https://github.com/torvalds/linux/blob/master/drivers/hid/hid-sony.c)
and the Windows feature-report read in the
[RPCS3 DualShock 3 handler](https://github.com/RPCS3/rpcs3/blob/master/rpcs3/Input/ds3_pad_handler.cpp).
