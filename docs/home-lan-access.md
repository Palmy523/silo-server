# Home LAN access (Google TV, phones)

`localhost:8090` only works on the desktop. Other devices need your PC’s **LAN IP** or a **local DNS name**.

## Recommended: `http://silo.lan:8090`

1. **Reserve DHCP** on your router so this PC always gets the same IPv4 (e.g. `192.168.1.168` on Wi‑Fi).
2. **Local DNS** on the router (wording varies by brand):
   - Host: `silo.lan` (or `silo.home`)
   - Points to: that reserved IP
3. In the **Silo app** on Google TV Streamer, server URL: **`http://silo.lan:8090`**

Run the helper (prints your IP and steps):

```powershell
powershell -File scripts/home/lan-access.ps1
```

Allow Windows Firewall for private networks (admin PowerShell):

```powershell
powershell -File scripts/home/lan-access.ps1 -OpenFirewall
```

## Shorter URL (no port): `http://silo.lan`

After DNS is set, start the optional Caddy reverse proxy on port **80**:

```powershell
powershell -File scripts/home/lan-access.ps1 -OpenFirewall -EnableLanGate
```

Then use **`http://silo.lan`** in the Silo app. (Port 80 must be free on the desktop.)

## Without router DNS

- **IP (always works):** `http://192.168.x.x:8090` — run `lan-access.ps1` for the current address.
- **mDNS:** Rename the PC to `Silo`, reboot, use **`http://silo.local:8090`** on Android/Google TV if `.local` resolves on your network.

Docker publishes Silo on **`0.0.0.0:8090`** by default, so LAN clients can reach it once firewall and DNS (or IP) are correct.
