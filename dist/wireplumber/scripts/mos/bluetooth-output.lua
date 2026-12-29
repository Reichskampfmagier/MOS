-- MOS: подключились наушники или колонка Bluetooth — звук идёт в них.
--
-- Сам WirePlumber помнит прошлый ручной выбор и оставил бы звук в колонках. Поэтому новое устройство выбирается так
-- же, как это сделал бы человек в volume. Отключилось — WirePlumber сам вернёт звук туда, где он был. Выбрали вручную
-- другое, пока устройство подключено, — так и остаётся: смена профиля (разговор через гарнитуру) пересоздаёт узел, но
-- устройство то же.

log = Log.open_topic ("s-mos-bluetooth")

seen = {} -- device.id уже подключённых

SimpleEventHook {
  name = "mos/bluetooth-output",
  interests = {
    EventInterest {
      Constraint { "event.type", "=", "node-added" },
      Constraint { "media.class", "=", "Audio/Sink" },
      Constraint { "node.name", "#", "bluez_output.*" },
    },
  },
  execute = function (event)
    local node = event:get_subject ()
    local id = node.properties ["device.id"]
    if id == nil or seen [id] then
      return
    end
    local om = event:get_source ():call ("get-object-manager", "metadata")
    local metadata = om:lookup { Constraint { "metadata.name", "=", "default" } }
    if metadata == nil then
      return
    end
    seen [id] = true
    log:info (node, "new output " .. node.properties ["node.name"])
    metadata:set (0, "default.configured.audio.sink", "Spa:String:JSON",
        Json.Object { ["name"] = node.properties ["node.name"] }:to_string ())
  end
}:register ()

SimpleEventHook {
  name = "mos/bluetooth-output-gone",
  interests = {
    EventInterest {
      Constraint { "event.type", "=", "device-removed" },
    },
  },
  execute = function (event)
    -- У самого устройства номера уже нет (bound-id сброшен), он остался в событии.
    seen [event:get_properties () ["object.id"]] = nil
  end
}:register ()
