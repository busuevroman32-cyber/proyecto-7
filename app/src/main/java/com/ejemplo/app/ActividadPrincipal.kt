package com.ejemplo.app

import android.app.Activity
import android.os.Bundle
import android.widget.Button
import android.widget.TextView

/**
 * Pantalla de entrada del proyecto (creada por Hefesto).
 *
 * Usa la plataforma de Android a secas, sin bibliotecas externas: así el primer APK compila
 * rápido y sin depender de la red. El botón cuenta toques para que se vea que la app responde;
 * cámbialo por lo que quieras, o pídele al agente que la amplíe.
 */
class ActividadPrincipal : Activity() {

    private var toques = 0

    override fun onCreate(estado: Bundle?) {
        super.onCreate(estado)
        setContentView(R.layout.actividad_principal)

        val cuenta = findViewById<TextView>(R.id.cuenta)
        findViewById<Button>(R.id.boton).setOnClickListener {
            toques++
            cuenta.text = resources.getQuantityString(R.plurals.toques, toques, toques)
        }
    }
}
