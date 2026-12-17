import frappe
from frappe.model.document import Document
from frappe.utils import flt


class MeterReading(Document):
    def validate(self):
        if flt(self.current_reading) < flt(self.previous_reading):
            frappe.throw("Current reading is below the previous reading")

    def on_update(self):
        self.consumption = flt(self.current_reading) - flt(self.previous_reading)
        self.save()
