package com.netmode.app

import android.Manifest
import android.annotation.SuppressLint
import android.bluetooth.BluetoothAdapter
import android.bluetooth.BluetoothManager
import android.bluetooth.le.AdvertiseCallback
import android.bluetooth.le.AdvertiseData
import android.bluetooth.le.AdvertiseSettings
import android.bluetooth.le.ScanCallback
import android.bluetooth.le.ScanFilter
import android.bluetooth.le.ScanResult
import android.bluetooth.le.ScanSettings
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.ParcelUuid
import androidx.core.content.ContextCompat
import java.util.UUID

/** One nearby device found over Bluetooth Low Energy. */
data class NetSendBtPeer(
    val address: String,
    val name: String,
    val ip: String,
    val port: Int
)

/**
 * NetSend Nearby Bluetooth discovery (v0.6.0).
 *
 * Android only: phones and tablets advertise a small BLE service data payload
 * (IPv4 address + NetSend TCP port) under a dedicated 128-bit NetSend UUID and
 * scan for the same UUID. The payload lets a found device be used for a normal
 * encrypted NetSend transfer over the LAN (which also covers networks where
 * UDP multicast discovery is blocked). Runtime Bluetooth permissions are
 * requested by the activity only when the user opens the NetSend tab or taps
 * Scan; this class re-checks them before every platform call and degrades
 * quietly when Bluetooth is off, denied or unsupported.
 */
class NetSendBluetooth(private val context: Context, private val onChanged: () -> Unit) {

    companion object {
        /** Dedicated NetSend BLE service UUID ("netsend" marker in the first half). */
        val SERVICE_UUID: UUID = UUID.fromString("6e747365-6e64-4e53-8000-000000000001")
        private val SERVICE_PARCEL: ParcelUuid = ParcelUuid(SERVICE_UUID)

        /** Runtime permissions needed for BLE advertising + scanning. */
        fun requiredPermissions(): Array<String> =
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                arrayOf(
                    Manifest.permission.BLUETOOTH_SCAN,
                    Manifest.permission.BLUETOOTH_CONNECT,
                    Manifest.permission.BLUETOOTH_ADVERTISE
                )
            } else {
                // Android 11 and lower guard BLE scanning with location.
                arrayOf(Manifest.permission.ACCESS_FINE_LOCATION)
            }

        fun hasPermissions(context: Context): Boolean =
            requiredPermissions().all {
                ContextCompat.checkSelfPermission(context, it) == PackageManager.PERMISSION_GRANTED
            }

        /** Encodes an IPv4 address and TCP port into the 6-byte BLE service data. */
        fun encodePayload(ip: String, port: Int): ByteArray {
            val out = ByteArray(6)
            val parts = ip.split(".")
            if (parts.size == 4) {
                var ok = true
                val values = IntArray(4)
                for (i in 0 until 4) {
                    val v = parts[i].toIntOrNull()
                    if (v == null || v < 0 || v > 255) {
                        ok = false
                        break
                    }
                    values[i] = v
                }
                if (ok) {
                    for (i in 0 until 4) out[i] = values[i].toByte()
                }
            }
            out[4] = ((port shr 8) and 0xff).toByte()
            out[5] = (port and 0xff).toByte()
            return out
        }
    }

    private val manager = context.getSystemService(Context.BLUETOOTH_SERVICE) as? BluetoothManager
    private val adapter: BluetoothAdapter? get() = try {
        manager?.adapter
    } catch (_: Throwable) {
        null
    }

    private var scanCallback: ScanCallback? = null
    private var advertiseCallback: AdvertiseCallback? = null
    private var scanning = false
    private var advertising = false
    private var advertisePayload: ByteArray? = null
    private val found = LinkedHashMap<String, NetSendBtPeer>()

    /** One of "", "unsupported", "off", "denied", "scanning", "ready". */
    var status: String = ""
        private set
    var lastError: String = ""
        private set

    fun isSupported(): Boolean = try {
        adapter != null && context.packageManager.hasSystemFeature(PackageManager.FEATURE_BLUETOOTH_LE)
    } catch (_: Throwable) {
        false
    }

    fun isEnabled(): Boolean = try {
        adapter?.isEnabled == true
    } catch (_: Throwable) {
        false
    }

    fun peers(): List<NetSendBtPeer> = found.values.toList()

    /** Updates the IPv4/port announced while advertising. */
    fun setAdvertisePayload(ip: String, port: Int) {
        advertisePayload = encodePayload(ip, port)
    }

    /**
     * Starts BLE advertising and scanning when permissions and Bluetooth are
     * available. Returns true when scanning started.
     */
    @SuppressLint("MissingPermission")
    fun start(): Boolean {
        if (!isSupported()) {
            status = "unsupported"
            onChanged()
            return false
        }
        if (!hasPermissions(context)) {
            status = "denied"
            onChanged()
            return false
        }
        if (!isEnabled()) {
            status = "off"
            onChanged()
            return false
        }
        startAdvertisingInternal()
        return startScanningInternal()
    }

    @SuppressLint("MissingPermission")
    private fun startScanningInternal(): Boolean {
        if (scanning) return true
        val ble = try {
            adapter?.bluetoothLeScanner
        } catch (_: Throwable) {
            null
        }
        if (ble == null) {
            status = "unsupported"
            onChanged()
            return false
        }
        val filter = ScanFilter.Builder().setServiceUuid(SERVICE_PARCEL).build()
        val settings = ScanSettings.Builder()
            .setScanMode(ScanSettings.SCAN_MODE_LOW_LATENCY)
            .build()
        val callback = object : ScanCallback() {
            override fun onScanResult(callbackType: Int, result: ScanResult?) {
                handleResult(result)
            }

            override fun onBatchScanResults(results: MutableList<ScanResult>?) {
                results?.forEach { handleResult(it) }
            }

            override fun onScanFailed(errorCode: Int) {
                scanning = false
                lastError = "scan_failed_$errorCode"
                onChanged()
            }
        }
        return try {
            ble.startScan(listOf(filter), settings, callback)
            scanCallback = callback
            scanning = true
            status = "scanning"
            onChanged()
            true
        } catch (_: Throwable) {
            status = "denied"
            onChanged()
            false
        }
    }

    @SuppressLint("MissingPermission")
    private fun startAdvertisingInternal() {
        if (advertising) return
        val bleAdvertiser = try {
            adapter?.bluetoothLeAdvertiser
        } catch (_: Throwable) {
            null
        }
        if (bleAdvertiser == null) return
        val builder = AdvertiseData.Builder()
            .setIncludeDeviceName(false)
            .addServiceUuid(SERVICE_PARCEL)
        advertisePayload?.let { builder.addServiceData(SERVICE_PARCEL, it) }
        val scanResponse = AdvertiseData.Builder()
            .setIncludeDeviceName(true)
            .build()
        val settings = AdvertiseSettings.Builder()
            .setAdvertiseMode(AdvertiseSettings.ADVERTISE_MODE_LOW_LATENCY)
            .setConnectable(false)
            .setTimeout(0)
            .build()
        val callback = object : AdvertiseCallback() {
            override fun onStartSuccess(settingsInEffect: AdvertiseSettings?) {
                advertising = true
            }

            override fun onStartFailure(errorCode: Int) {
                advertising = false
                lastError = "advertise_failed_$errorCode"
            }
        }
        try {
            bleAdvertiser.startAdvertising(settings, builder.build(), scanResponse, callback)
            advertiseCallback = callback
            advertising = true
        } catch (_: Throwable) {
            advertising = false
        }
    }

    @SuppressLint("MissingPermission")
    private fun handleResult(result: ScanResult?) {
        if (result == null) return
        val device = result.device ?: return
        val address = try {
            device.address ?: return
        } catch (_: Throwable) {
            return
        }
        val record = result.scanRecord
        var ip = ""
        var port = 0
        val data = try {
            record?.getServiceData(SERVICE_PARCEL)
        } catch (_: Throwable) {
            null
        }
        if (data != null && data.size >= 6) {
            val a = data[0].toInt() and 0xff
            val b = data[1].toInt() and 0xff
            val c = data[2].toInt() and 0xff
            val d = data[3].toInt() and 0xff
            val p = ((data[4].toInt() and 0xff) shl 8) or (data[5].toInt() and 0xff)
            if ((a or b or c or d) != 0) ip = "$a.$b.$c.$d"
            port = p
        }
        val name = try {
            record?.deviceName?.takeIf { it.isNotBlank() } ?: device.name?.takeIf { it.isNotBlank() }
        } catch (_: Throwable) {
            null
        } ?: "Bluetooth device"
        val peer = NetSendBtPeer(
            address = address,
            name = name,
            ip = ip,
            port = if (port in 1..65535) port else 53319
        )
        val previous = found[address]
        if (previous == null || previous != peer) {
            found[address] = peer
            onChanged()
        }
    }

    /** Stops BLE scanning and advertising and forgets found devices. */
    fun stop() {
        stopScanning()
        stopAdvertising()
        val hadPeers = found.isNotEmpty()
        found.clear()
        scanning = false
        advertising = false
        if (hadPeers) onChanged()
    }

    @SuppressLint("MissingPermission")
    fun stopScanning() {
        val callback = scanCallback
        scanCallback = null
        scanning = false
        if (callback != null) {
            try {
                adapter?.bluetoothLeScanner?.stopScan(callback)
            } catch (_: Throwable) {
            }
        }
    }

    @SuppressLint("MissingPermission")
    private fun stopAdvertising() {
        val callback = advertiseCallback
        advertiseCallback = null
        advertising = false
        if (callback != null) {
            try {
                adapter?.bluetoothLeAdvertiser?.stopAdvertising(callback)
            } catch (_: Throwable) {
            }
        }
    }
}
