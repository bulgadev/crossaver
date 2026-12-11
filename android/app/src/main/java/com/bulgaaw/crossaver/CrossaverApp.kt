package com.bulgaaw.crossaver

import android.app.Application
import com.bulgaaw.crossaver.core.mobile.Mobile
import com.bulgaaw.crossaver.data.TreeStorage

class CrossaverApp : Application() {
    override fun onCreate() {
        super.onCreate()
        // Emulator folders picked as document trees are read through this.
        Mobile.setStorage(TreeStorage(this))
    }
}
